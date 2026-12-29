# Naive Terminator

A standalone Docker deployment of NaiveProxy using the Naive-compatible Caddy
`forward_proxy` module.

Naive Terminator has three modes:

- `direct`: terminate Naive and connect directly to the destination requested by the client.
- `upstream`: terminate Naive and forward the decrypted TCP stream to one fixed
  IP/domain and port.
- `relay`: terminate Naive and forward each requested destination through a
  configured SOCKS5 server.

## Architecture

### Direct mode

```text
NaiveProxy client
       |
       | Naive over TLS
       v
Naive Terminator
       |
       | TCP to the requested CONNECT destination
       v
Internet / requested service
```

The client chooses the destination.

### Upstream mode

```text
NaiveProxy client
       |
       | Naive over TLS
       v
Naive Terminator
       |
       | Fixed TCP connection
       v
Configured IP/domain:port
```

The client cannot choose the actual TCP destination in this mode. The
terminator ignores the destination in the client's CONNECT request and always
opens a TCP connection to `UPSTREAM_TARGET`.

The terminator does not inspect the bytes sent over that connection. For
example, those bytes may be a VLESS/Reality stream that is decrypted upstream.

One terminator instance has one public listener and one fixed destination.


### Relay mode

```text
NaiveProxy client
       |
       | Naive over TLS
       v
Naive Terminator
       |
       | HTTP CONNECT
       v
Fixed Connector
       |
       | SOCKS5 CONNECT
       v
SOCKS5 server (Xray / sing-box / other)
       |
       | TCP connection
       v
Requested destination
```

The client chooses the destination. The connector passes the original
hostname and port to the SOCKS5 server, which establishes the connection.

## Requirements

- Linux
- Docker
- Docker Compose
- Public DNS record for `DOMAIN`
- Public TCP port 443 reachable for automatic TLS issuance

## Installation

Edit `.env`:

```bash
cp .env.example .env
nano .env
```

Set at least:

- `DOMAIN`
- `ACME_EMAIL`
- `MODE`
- `LISTEN_PORT`

Then set up and start:

```bash
chmod +x naive_terminator entrypoint.sh
./naive_terminator init
./naive_terminator start
./naive_terminator status
```


Caddy stores certificates and state in the local `./data` directory.
Generated Caddy configuration is stored in `./config/caddy`.

## Direct mode setup

Set:

```dotenv
MODE=direct
UPSTREAM_TARGET=
```

The direct-mode configuration allows all destinations but still blocks private, loopback, link-local and
reserved IP ranges to reduce the risk of exposing internal services.

The ACL applies to destinations, not to the Naive server's own listening hostname.

The Caddy forward proxy does not impose a destination port whitelist in this
configuration. It can therefore carry services on non-standard TCP ports, subject to the destination ACL.  

## Upstream mode setup

Set:

```dotenv
MODE=upstream
UPSTREAM_TARGET=host.docker.internal:31816
```

`UPSTREAM_TARGET` must be one `host:port` value.

Examples:

```dotenv
# Socat listener published on the same VPS host
UPSTREAM_TARGET=host.docker.internal:31816

# Remote IPv4 destination
UPSTREAM_TARGET=210.175.10.250:31816

# Remote DNS name
UPSTREAM_TARGET=relay.example.net:443

Important Docker networking detail:
```

- `127.0.0.1` means the Naive Terminator container itself.
- `host.docker.internal` resolves to the Docker host gateway on supported
  Docker Compose installations using the configured `host-gateway` mapping.
- For a socat (or other forward proxy) container published on the VPS host, use
  `host.docker.internal:<published-port>`.
- For a service on another container, attach both containers to a shared
  Docker network and use its service/container DNS name.


## Relay mode setup
Relay mode forwards each requested destination through a SOCKS5 server.

Set:

```dotenv
MODE=relay
UPSTREAM_TARGET=host.docker.internal:1080
```

UPSTREAM_TARGET identifies the SOCKS5 server, not the final destination.

For every CONNECT request, the connector:
1. Extracts the requested hostname and port.
2. Connects to the configured SOCKS5 server.
3. Negotiates SOCKS5 with no authentication.
4. Sends a SOCKS5 CONNECT request for the original destination.
5. Relays traffic bidirectionally.
DNS resolution
When the requested destination is a domain name, the connector sends
that domain name to the SOCKS5 server without resolving it locally.

The SOCKS5 server performs destination DNS resolution.

This allows the SOCKS5 server's DNS and routing policies to determine
how destination names are resolved.
Authentication and protocol support
The initial implementation supports SOCKS5 CONNECT without authentication.

SOCKS5 UDP ASSOCIATE is not supported. Relay mode carries TCP connections
only.

If the SOCKS5 server is unavailable, rejects authentication or refuses
the destination, the connector returns an error. It never falls back
to a direct connection.
Docker networking
If the SOCKS5 server runs on the VPS host:

```dotenv
MODE=relay
UPSTREAM_TARGET=host.docker.internal:1080
```

The SOCKS5 service must listen on an address reachable from the Docker
container. A service bound exclusively to the host's 127.0.0.1
will not normally be reachable through host.docker.internal.

If the SOCKS5 server runs in another container, attach both containers
to a shared Docker network and use its service name:

```dotenv
MODE=relay
UPSTREAM_TARGET=xray:1080
```

Do not expose an unauthenticated SOCKS5 listener publicly. Restrict
access to the listener using firewall rules and Docker networking.


## TLS certificate

Naive Terminator requires a publicly trusted TLS certificate for `DOMAIN`.

This project uses [acme.sh](https://github.com/acmesh-official/acme.sh) to obtain and renew certificates.

### Install acme.sh

Install cron first to enable automatic certificate renewal.

**Debian / Ubuntu:**

```bash
apt update
apt install -y cron
systemctl enable --now cron
```

Install acme.sh with your email address:

```bash
curl https://get.acme.sh | sh -s email=YOUR_EMAIL
```

### Configure Let's Encrypt

acme.sh uses ZeroSSL by default. Set Let's Encrypt as the default CA:

```bash
/root/.acme.sh/acme.sh --set-default-ca --server letsencrypt
```

### Issue the certificate

Before issuing the certificate, ensure:

- `DOMAIN` resolves to the VPS public IP.
- TCP port 80 is reachable from the internet.
- No other service is listening on TCP port 80.

Create the certificate directory:

```bash
mkdir -p certs
chmod 700 certs
```

Issue the certificate using standalone HTTP-01 validation:

```bash
/root/.acme.sh/acme.sh --issue \
  --server letsencrypt \
  --standalone \
  -d YOUR_DOMAIN
```

### Install the certificate

Install the certificate into the paths expected by the Caddy configuration:

```bash
/root/.acme.sh/acme.sh --install-cert \
  -d YOUR_DOMAIN \
  --key-file "$(pwd)/certs/YOUR_DOMAIN.key" \
  --fullchain-file "$(pwd)/certs/fullchain.cer"
```

Replace `YOUR_DOMAIN` with the value configured in `.env`.

The resulting directory should contain:

```text
certs/
├── fullchain.cer
└── YOUR_DOMAIN.key
```

The private key is installed with restricted permissions.

### Start Naive Terminator

Start the service only after the certificate files have been installed:

```bash
./naive_terminator init
./naive_terminator start
./naive_terminator status
```

### Renewal

acme.sh installs a cron job that checks certificates for renewal automatically.

Standalone HTTP-01 renewal requires TCP port 80 to remain available. Ensure that the VPS firewall and provider firewall allow inbound TCP port 80.

The `--install-cert` command registers the certificate installation paths for subsequent renewals.


## NaiveProxy client

Example client configuration:

```json
{
  "listen": "socks://127.0.0.1:1080",
  "proxy": "https://your_username:your_password@proxy.example.com"
}
```

The local SOCKS5 listener is available at `127.0.0.1:1080`.

## Management

The `naive_terminator` script provides the following commands:

| Command | Description |
|---|---|
| `init` | Generate and validate the Caddy configuration |
| `start` | Build and start the service |
| `stop` | Stop the service |
| `restart` | Validate configuration and recreate the container |
| `status` | Show container status |
| `logs` | Follow service logs |
| `update` | Rebuild the image and restart the service |
| `down` | Remove the container while preserving local data |
| `help` | Show available commands |

Examples:

```bash
# Initialize configuration
./naive_terminator init

# Build and start
./naive_terminator start

# Check status
./naive_terminator status

# Follow logs
./naive_terminator logs

# Restart
./naive_terminator restart

# Rebuild and update
./naive_terminator update

# Stop
./naive_terminator stop

# Remove container
./naive_terminator down

# Show help
./naive_terminator help
```

The `down` command removes the container but preserves the local `data/`, `config/caddy/` and `certs/` directories.

The `validate` command is not implemented. Configuration validation is performed by `init`, `restart` and `update`.

## Limitations

- All modes carry TCP streams only.
- Upstream mode uses one fixed TCP destination per instance.
- Relay mode requires a reachable SOCKS5 server.
- Relay mode initially supports SOCKS5 without authentication.
- Relay mode does not implement SOCKS5 UDP ASSOCIATE.
