from copy import deepcopy
from pathlib import Path
from zipfile import ZipFile
from lxml import etree as ET

run_dir = Path(__file__).resolve().parent
workspace = run_dir.parents[1]
desktop = Path.home() / 'Desktop'
source = run_dir / 'resume-original.docx'
destination = desktop / '我的简历_GOIM原理版.docx'
ns = {'w': 'http://schemas.openxmlformats.org/wordprocessingml/2006/main'}
w = '{' + ns['w'] + '}'

replacements = [
    ('项目简介：GoIM', '项目简介', '基于 Go 开发即时通讯后端，通过 WebSocket、gRPC 与 Kafka 实现单聊、群聊、跨网关在线投递、离线消息补拉及会话已读进度管理。'),
    ('高并发长连接网关', '长连接与背压控制', '通过独立读写协程与有界队列解耦消息分发和网络写入，队列饱和时断开慢连接，结合心跳超时回收失活连接。'),
    ('消息顺序与幂等保障', '会话序号与发送幂等', '会话行锁串行分配递增序号，联合唯一键约束发送者与客户端消息 ID；重复发送返回原结果，复用幂等键修改正文时拒绝处理。'),
    ('Outbox 可靠事件投递', '事务 Outbox 与可靠发布', '消息、幂等记录与事件同事务提交，异步发布至 Kafka，失败事件保留重试；通过 READ COMMITTED 与 SKIP LOCKED 避免间隙锁阻塞写入，前序事件检查约束同会话发布顺序，按会话哈希分区。'),
    ('Redis 在线状态最终一致性', '在线路由与离线补偿', 'Redis 路由以 TTL 续租，Lua 校验归属后原子续租或删除，避免旧网关误删新路由；通过 gRPC 跨网关推送，HTTP 与 WebSocket 按会话序号补拉离线消息。'),
]

with ZipFile(source) as original:
    root = ET.fromstring(original.read('word/document.xml'))
    paragraphs = root.xpath('//w:body//w:p', namespaces=ns)
    edited = []
    for needle, title, body in replacements:
        matches = [p for p in paragraphs if needle in ''.join(p.xpath('.//w:t/text()', namespaces=ns))]
        assert len(matches) == 1, (needle, len(matches))
        paragraph = matches[0]
        runs = paragraph.findall(w + 'r')
        label_style = None
        body_style = None
        for run in runs:
            properties = run.find(w + 'rPr')
            if properties is not None:
                if properties.find(w + 'b') is not None and label_style is None:
                    label_style = deepcopy(properties)
                if properties.find(w + 'b') is None:
                    body_style = deepcopy(properties)
        for child in list(paragraph):
            if child.tag == w + 'r':
                paragraph.remove(child)
        label = title + '  ' if title == '项目简介' else '•  ' + title + '  '
        for value, properties, bold in [(label, label_style, True), (body, body_style, False)]:
            run = ET.SubElement(paragraph, w + 'r')
            if properties is not None:
                run.append(deepcopy(properties))
            props = run.find(w + 'rPr')
            if props is None:
                props = ET.SubElement(run, w + 'rPr')
            existing_bold = props.find(w + 'b')
            if existing_bold is not None:
                props.remove(existing_bold)
            if bold:
                ET.SubElement(props, w + 'b')
            text = ET.SubElement(run, w + 't')
            text.set('{http://www.w3.org/XML/1998/namespace}space', 'preserve')
            text.text = value
        edited.append(title + '  ' + body)
    with ZipFile(destination, 'w') as output:
        for entry in original.infolist():
            content = ET.tostring(root, xml_declaration=True, encoding='UTF-8', standalone=True) if entry.filename == 'word/document.xml' else original.read(entry.filename)
            output.writestr(entry, content)

with ZipFile(source) as original, ZipFile(destination) as updated:
    assert original.namelist() == updated.namelist()
    for name in original.namelist():
        if name != 'word/document.xml':
            assert original.read(name) == updated.read(name), name
    before = ET.fromstring(original.read('word/document.xml')).xpath('//w:body//w:p', namespaces=ns)
    after = ET.fromstring(updated.read('word/document.xml')).xpath('//w:body//w:p', namespaces=ns)
    assert len(before) == len(after)
    changed = [i for i, (a, b) in enumerate(zip(before, after)) if ET.tostring(a) != ET.tostring(b)]
    assert changed == [28, 31, 32, 33, 34], changed

(run_dir / 'resume-goim-text.txt').write_text('\n\n'.join(edited), encoding='utf-8')
print(destination)
print('Updated five GoIM paragraphs; all other paragraphs and ZIP parts verified unchanged.')
