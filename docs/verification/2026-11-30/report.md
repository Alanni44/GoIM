# GoIM 简历数据实测报告

2026 年 11 月 30 日在本机独立 Docker Compose 项目中执行验证。连接、消息、MySQL、Redis、Kafka 和双向 TLS RPC 均运行真实实现。测试用户通过隔离数据库创建，JWT 使用测试部署密钥签发，消息通过正常 HTTP、WebSocket 和 RPC 入口处理，保留默认限流。

## 环境与统计口径

| 项目 | 条件 |
| --- | --- |
| 主机 | AMD Ryzen 7 7435H，8 核 16 线程，15.74 GiB 物理内存 |
| Docker Desktop | Linux engine 29.7.2，16 个逻辑 CPU，约 7.63 GiB 共享内存上限 |
| 应用运行时 | Go 1.26，六个应用进程各设 GOMAXPROCS=2，没有独立两核 CPU 配额 |
| 拓扑 | API、两个 Gateway、Message、Outbox、Push、MySQL 8.4、Redis 7.4、Kafka 3.9，均在同一主机 |
| 程序版本 | 当前工作区源码编译 Linux 二进制后挂载启动，容器镜像只提供运行基础环境 |
| 认证夹具 | SQL 创建测试用户并签发测试 JWT，未测注册登录吞吐 |
| 隔离 | Compose 项目 goim-resume-20261130，独立数据库和网络，宿主机端口 18080/18081/18082/23306/26379/29092 |
| 统计 | 延迟由同一个负载进程计时，P50/P95/P99 使用 nearest-rank；消息大小指正文 UTF-8 字节数 |

ACK 延迟从调用发送开始计时，截止于发送方读到 ACK。送达延迟从发送开始计时，截止于接收方读到对应 MESSAGE。两者分别统计。连接创建和夹具准备不计入 ACK 延迟，发送样本使用持续连接。负载进程位于 Windows，服务运行在同机 WSL2 容器内。

测试是给定负载的验证，没有搜索最大连接数、最大吞吐，也没有跨机器和长时间稳定性结论。

原始环境、源码清单与应用二进制哈希分别保存在 [environment.json](environment.json)、[修正前源码哈希](source-manifest.json)、[修正后源码哈希](source-manifest-after.json) 和 [应用二进制哈希](application-binaries.json)。源码基于 16438dd 工作区并包含未提交改动，单用该提交号不能复原完整程序。

## 连接存活验证

单个测试账号在 Gateway 2 建立 1000 条 WebSocket，全部取得应用 PONG 后开始保持 60 秒，每条连接每 10 秒发送应用心跳。

| 观测 | 结果 |
| --- | --- |
| 建立连接 | 1000 条，准备时间约 0.59 秒 |
| 保持 60 秒后仍在线 | 1000/1000，客户端与网关 active 指标一致 |
| PONG 计数 | 7000，包含连接准备与保持期间 |
| 网关容器内存快照 | 66.22 MiB |
| 网关 Go heap 快照 | 32,956,640 字节，约 31.43 MiB |
| 网关 goroutine 快照 | 3013 |

这是同一账号下的多连接验证。它证明本次 1000 条连接可保持在线，没有验证 1000 个独立用户的路由续租开销。内存值是当时容器总量快照，不能解释成峰值或每条连接的增量成本。原始指标见 [idle-valid.json](idle-valid.json)。

## 实测发现的 Outbox 阻塞与修正

初始持续发送计划为 20 对会话，每对 6 条、间隔 5 秒，执行中出现可重试错误。另一次 20 对会话、每对 3 条、间隔 1 秒的诊断也出现相同问题。

MySQL performance_schema 捕获到发送事务在 INSERT outbox_events 时等待 idx_outbox_events_unpublished 上的 X,GAP 锁，请求方锁为 X,GAP,INSERT_INTENTION。发布器在默认 REPEATABLE READ 下锁定未发布记录及索引间隙，并在事务内同步等待 Kafka 发布，导致新事件插入被拖住。证据见 [锁等待快照](lock-waits-monitored.txt)、[持续场景失败记录](load-valid.json) 和 [复现场景失败记录](burst-monitor.json)。

本次针对该实测问题做了两处修正。

- Outbox 领取事务显式使用 READ COMMITTED，避免队列范围读取的间隙锁阻塞后续事件插入。同会话的前序事件检查和 FOR UPDATE SKIP LOCKED 仍约束领取顺序。
- Kafka Writer 设置 BatchSize=1。当前发布循环每次同步发布一条，不能在该循环内积累客户端批次，因此取消默认等待凑批的额外延迟。RequireAll 和按会话 key 的哈希分区保持原配置。

回归测试直接在真实 MySQL 上持有已领取批次，同时通过真实 MessageRepository 发送下一条消息。原实现因插入超时失败，修正后成功提交。测试还检查第二个发布器不能跳过同会话前序事件。见 [修正前失败](outbox-regression-before.log)、[修正后通过](outbox-regression-after-focused.log) 和 [补丁](outbox-fix.diff)。

## 消息确认与实际送达

### 同负载单轮样本

20 对用户分别连接两个网关，总计 40 条持续连接，每对同时发送一条 256 字节正文的消息。

| 指标 | 修正前 | 修正后 |
| --- | --- | --- |
| ACK / 最终唯一送达 | 20/20，20/20 | 20/20，20/20 |
| ACK P99 | 27.79 ms | 37.90 ms |
| 实际送达 P99 | 20,264.27 ms | 2,992.19 ms |
| 从发送开始到全部送达 | 20.26 秒 | 2.99 秒 |

这两次是单轮样本，提供具体对照，不能将它们推导为所有负载下的固定性能提升率。原始记录见 [修正前单轮](burst-diagnostic.json) 和 [修正后单轮](burst-after.json)。

### 修正后的持续收发

20 对会话，每对每秒发送一条，共 50 条。总计 40 条持续连接、1000 条 256 字节正文消息，计划总速率约 20 条/秒。

| 指标 | 结果 |
| --- | --- |
| ACK | 1000/1000 |
| 最终唯一送达 | 1000/1000 |
| 观测到的重复 MESSAGE | 0 |
| 发送阶段耗时 | 49.05 秒 |
| 从开始发送到全部送达 | 55.45 秒 |
| ACK P50 / P95 / P99 | 33.27 / 46.72 / 55.48 ms |
| 实际送达 P50 / P95 / P99 | 3387.52 / 10195.58 / 11602.38 ms |

1000 条消息在观察窗口内全部确认并送达，ACK P99 约 55.48 ms。实际送达仍存在约 11.60 秒的 P99 延迟，说明异步链路还有性能瓶颈。简历可以明确写 ACK P99，不能将它表述为端到端延迟，也不能从本样本宣称已经达到最大吞吐。

记录包含 1000 个 ACK 延迟样本，以及各消息 ID、会话 ID、发送时间和接收时间，可独立重算分位数。见 [持续收发原始数据](sustained-after.json) 和 [运行期间容器快照](load-docker-stats.txt)。

## 幂等与 Kafka 故障恢复

### 发送幂等

通过正常 WebSocket 入口连续发送 20 次相同客户端消息 ID 和正文。20 次 ACK 返回同一消息 ID 与序号，MySQL 最终只有一条消息。相同键改正文时返回不可重试 ERROR。见 [idempotency-after.json](idempotency-after.json)。

### 暂停 Kafka 十秒

在 Kafka 容器暂停期间，通过 Gateway 发送十条消息，暂停总时长约 10.00 秒。暂停阶段直接查询数据库，确认十条正文与十条未发布事件均存在，然后恢复 Kafka。

| 指标 | 结果 |
| --- | --- |
| 暂停期间收到 ACK | 10/10 |
| 暂停期间持久化正文 | 10/10 |
| 暂停期间未发布 Outbox | 10/10 |
| 恢复后唯一送达 | 10/10 |
| 从 unpause 开始到全部接收 | 2.68 秒 |
| HTTP 历史查询 | 十条，序号 1 至 10 连续 |
| WebSocket SYNC | 对应十个消息 ID 全部返回 |

该场景验证十秒 Kafka 暂停期间的接受和后续恢复，没有模拟磁盘损坏、数据保留过期或多副本故障。见 [fault-after.json](fault-after.json)。

双网关注册登录、在线消息和离线补拉的现有验收也通过真实端点执行，测试未跳过。见 [integration.log](integration.log)。

## 慢接收方验证

首轮使用一个不读数据、仍发应用心跳的接收者及一个正常接收者，发送 90 条 60,000 字节正文。正常接收者收到 90/90，但三分钟观察中 slow-consumer 计数未增加，因此本轮没有触发队列饱和，不能用它声称已经验证了自动断开。见 [slow-after.json](slow-after.json)。

TCP 和代理缓冲也会吸收积压，消息数不足以填满全部缓冲时，未触发出站队列上限是可能结果。第二轮在默认每用户每分钟 100 条限制内分两批发送，共 180 条 60,000 字节正文，每批 90 条，两批开始时间间隔至少 61 秒。慢接收端请求 TCP 接收缓冲为 1024 字节，仍发送心跳，但不读取应用消息。

第二轮正常接收端收到 180/180，网关 slow-consumer 断开计数增加 1，整个场景耗时约 81.87 秒。这验证了本次样本中慢连接被断开、正常连接继续收取消息。见 [slow-180-after.json](slow-180-after.json)。本场景没有测量不同网络和并发规模下触发断开的时间分布。

## 可复跑方式

运行脚本为 [scripts/verify](../../../scripts/verify/main.go)，部署覆盖文件为 [docker-compose.verify.yml](../../../deploy/docker-compose.verify.yml)。使用新的独立数据库，初始迁移任务会建表。以下命令用于该隔离项目的首次启动。已有同名项目时先检查其迁移和数据状态，避免对存量数据重复执行初始迁移。脚本的端口与 Kafka 容器名对应本次项目，改用其他项目名时也需同步调整脚本。

本次启动示例中的路径均以仓库根目录为基准。

```powershell
$runDir = Join-Path (Get-Location) '.tmp/resume-verification-20261130'
$env:GOIM_RPC_CERT_DIR = Join-Path $runDir 'certs'
$env:GOIM_VERIFY_BIN_DIR = Join-Path $runDir 'bin'
$env:GOCACHE = Join-Path (Get-Location) '.gocache'
New-Item -ItemType Directory -Force -Path $env:GOIM_VERIFY_BIN_DIR | Out-Null

# 在新目录生成证书，并将当前源码编译为 Linux 二进制。
# 本次复用了已有 deploy-web 镜像，首次复跑可按当前 Dockerfile 构建相同用途的基础镜像。
docker build -t deploy-web .
go run ./scripts/gen-rpc-certs -out $env:GOIM_RPC_CERT_DIR
docker run --rm --mount "type=bind,source=${PWD},target=/src,readonly" --mount "type=bind,source=$env:GOIM_VERIFY_BIN_DIR,target=/out" -w /src -e GOMAXPROCS=2 -e GOFLAGS=-p=1 deploy-web sh -ec 'for app in api gateway message outbox push; do go build -o /out/$app ./cmd/$app; done'
docker compose -p goim-resume-20261130 -f deploy/docker-compose.yml -f deploy/docker-compose.verify.yml --profile integration up -d --no-build --wait

$env:GOIM_VERIFY_DSN = 'goim:goim@tcp(127.0.0.1:23306)/goim?parseTime=true'
go run ./scripts/verify -mode idle -connections 1000 -hold 60s -output "$runDir/idle.json"
go run ./scripts/verify -mode load -pairs 20 -messages 50 -interval 1s -output "$runDir/load.json"
go run ./scripts/verify -mode idempotency -output "$runDir/dedup.json"
go run ./scripts/verify -mode fault -output "$runDir/fault.json"
go run ./scripts/verify -mode slow -slow-messages 180 -output "$runDir/slow.json"
```

脚本的 fault 模式会 pause/unpause 硬编码项目 goim-resume-20261130 的 Kafka，只应对该独立验证项目使用。slow 模式按每批最多 90 条、窗口间隔 61 秒发送，以遵循当前默认限流。测试源码中的数据库账号与 JWT 密钥只对应本地验证配置。

## 证据与结果使用

简历补充的是已通过场景的数字与方法，完整报告同时保留持续发送失败、尚存的送达延迟，以及第一轮未触发断开的慢读样本。初次工具试跑因客户端字段不合协议失败，修正并用真实协议校验器回归后重跑，未将这类工具预检纳入产品性能数据。

真实数据库回归、完整 Go 测试及 go vet 记录见 [数据库与 Outbox 测试](outbox-regression-after.log)、[完整测试](unit-tests.log)、[静态检查](vet.log)。针对 Outbox、真实 MySQL 仓储和验证脚本执行的 race 检查也全部通过，见 [race-tests.log](race-tests.log)。数据库单测使用另建的 goim_verification_tests 数据库，与收发验证数据分开。验证脚本另有真实 WebSocket 协议测试和分位数测试。源数据应随简历中的数字一同保留，用于解释测量条件与复现。
