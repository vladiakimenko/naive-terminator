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

### Installation (Ubuntu / Debian)

Install the required utilities:

```bash
sudo apt update
sudo apt install -y curl jq xz-utils ca-certificates
```

Download the latest official Linux x64 release from [NaiveProxy GitHub Releases](https://github.com/klzgrad/naiveproxy/releases):

```bash
TMP_DIR=$(mktemp -d)

DOWNLOAD_URL=$(
  curl -fsSL https://api.github.com/repos/klzgrad/naiveproxy/releases/latest |
  jq -r '.assets[] | select(.name | endswith("linux-x64.tar.xz")) | .browser_download_url' |
  head -n 1
)

if [ -z "$DOWNLOAD_URL" ]; then
  echo "Could not find a Linux x64 release"
  exit 1
fi

curl -fL "$DOWNLOAD_URL" -o "$TMP_DIR/naiveproxy.tar.xz"
tar -xJf "$TMP_DIR/naiveproxy.tar.xz" -C "$TMP_DIR"

NAIVE_BIN=$(find "$TMP_DIR" -type f -name naive -executable -print -quit)

if [ -z "$NAIVE_BIN" ]; then
  echo "NaiveProxy executable not found in the archive"
  exit 1
fi

mkdir -p "$HOME/.local/bin"
install -m 755 "$NAIVE_BIN" "$HOME/.local/bin/naive"

rm -rf "$TMP_DIR"
```

Ensure `$HOME/.local/bin` is in your `PATH`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

Check the installation:

```bash
naive --version
```

### Client configuration

Create the configuration directory and file:

```bash
mkdir -p ~/.config/naiveproxy
nano ~/.config/naiveproxy/config.json
```

Example configuration:

```json
{
  "listen": "socks://127.0.0.1:1080",
  "proxy": "https://your_username:your_password@proxy.example.com:443",
  "log": ""
}
```

Configuration parameters:

| Parameter | Description |
|---|---|
| `listen` | Local proxy listener. `socks://127.0.0.1:1080` starts a SOCKS5 proxy accessible only from the local machine. |
| `proxy` | Remote NaiveProxy server URL, including protocol, credentials, hostname and port. |
| `log` | Application log destination. An empty string sends logs to the terminal (stderr). A file path writes logs to that file. |
| `log-net-log` | Optional path for Chromium NetLog output, used for detailed network diagnostics. |

**Logging examples**

Console logging:

```json
"log": ""
```

Write application logs to a file:

```json
"log": "/home/user/.config/naiveproxy/naive.log"
```

Enable detailed Chromium NetLog:

```json
"log-net-log": "/home/user/.config/naiveproxy/netlog.json"
```

NetLog files can be inspected using the [Chromium NetLog Viewer](https://netlog-viewer.appspot.com/).

NetLog may contain sensitive connection metadata, URLs and other diagnostic information. Avoid sharing it publicly without reviewing its contents.

### Running the client

Start NaiveProxy using the configuration file:

```bash
naive ~/.config/naiveproxy/config.json
```

The local SOCKS5 listener is then available at:

```text
127.0.0.1:1080
```

Stop the client with `Ctrl+C`.

### Testing the connection

Use curl through the local SOCKS5 listener:

```bash
curl -v --socks5-hostname 127.0.0.1:1080 https://ifconfig.me
```

The returned IP address should be the public IP address of the remote proxy's outbound connection.

For browsers, configure a SOCKS5 proxy:

- Host: `127.0.0.1`
- Port: `1080`
- Remote DNS: enabled

**Note:** `--socks5-hostname` and remote DNS ensure that destination hostnames are resolved through the proxy rather than locally.

See the official [NaiveProxy usage documentation](https://github.com/klzgrad/naiveproxy/blob/master/USAGE.txt) for additional options.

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

## Limitations

- All modes carry TCP streams only.
- Upstream mode uses one fixed TCP destination per instance.
- Relay mode requires a reachable SOCKS5 server.
- Relay mode initially supports SOCKS5 without authentication.
- Relay mode does not implement SOCKS5 UDP ASSOCIATE.
