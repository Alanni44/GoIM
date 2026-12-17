# Internal RPC security

Gateway → Message and Push → Gateway require mutual TLS. Message permits only client certificate URI `spiffe://goim/gateway`; Gateway delivery permits only `spiffe://goim/push`. Both unary and streaming calls are role-checked. A trusted CA, a valid client certificate, and the authorized role are all required. End-user JWTs do not authorize these internal RPCs. Gateway remains responsible for deriving the sender ID from its authenticated WebSocket session.

Every Message, Gateway, and Push process requires these file-path environment variables:

| Variable | Contents |
| --- | --- |
| `GOIM_RPC_CA_FILE` | PEM CA certificates trusted for RPC peers |
| `GOIM_RPC_CERT_FILE` | PEM service certificate and optional intermediate chain |
| `GOIM_RPC_KEY_FILE` | Matching PEM private key |

Missing, unreadable, or invalid configuration fails startup. TLS requires version 1.2 or later. Clients verify server certificates against the configured CA and the dialed hostname/IP; verification is never disabled. Issue server DNS/IP SANs for the names in Message addresses and Gateway presence routes. Caller roles use URI SANs, not Common Names or RPC metadata. Each instance should hold only its own private key. Provision and rotate credentials through your deployment's secret manager; restart services after rotating files. Production CA signing policy must control who can obtain each role URI and service DNS identity.

## Local development certificates

The Go generator needs no OpenSSL installation and creates fresh random credentials valid for 30 days. Its output directory must not already exist. Keep it outside the repository and Docker build context. The development CA private key is never saved; regenerating produces a new trust domain, so replace all service credentials together.

PowerShell, from the repository root:

```powershell
$env:GOIM_RPC_CERT_DIR = Join-Path $env:TEMP ('goim-rpc-' + [guid]::NewGuid().ToString('N'))
go run ./scripts/gen-rpc-certs -out $env:GOIM_RPC_CERT_DIR
docker compose -f deploy/docker-compose.yml --profile integration up --build
```

POSIX shell:

```sh
export GOIM_RPC_CERT_DIR="$(mktemp -d)/certs"
go run ./scripts/gen-rpc-certs -out "$GOIM_RPC_CERT_DIR"
docker compose -f deploy/docker-compose.yml --profile integration up --build
```

Compose mounts the CA and only each service's certificate/key read-only. Gateway gRPC ports are not published; HTTP/WebSocket ports remain 8081 and 8082. Set `GOIM_RPC_CERT_DIR` before any Compose command because Compose validates interpolation even for inactive profiles. This repository change does not run Docker or deploy services.

For directly run local processes, select the matching identity (Message=`message`, Gateway=`gateway-1` or `gateway-2`, Push=`push`) and set the three file variables. Generated certificates include each Compose service hostname plus localhost and loopback IP SANs. Keep the chosen connection address consistent with those SANs.

Tests can inject explicit gRPC dial options into `message.DialMessageService`, or explicit `Credentials` into `push.GRPCDialer`. Production entry points always configure mTLS; no environment flag enables plaintext fallback. The zero-value Push dialer also requires environment mTLS configuration.
