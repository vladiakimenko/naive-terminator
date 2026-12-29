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
````

The direct-mode configuration allows all destinations but still blocks private, loopback, link-local and
reserved IP ranges to reduce the risk of exposing internal services.

The ACL applies to destinations, not to the Naive server's own listening hostname.

The Caddy forward proxy does not impose a destination port whitelist in this
configuration. It can therefore carry services on non-standard TCP ports, subject to the destination ACL.

## Upstream mode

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

Install acme.sh:

```bash
curl https://get.acme.sh | sh
```

Create the certificate directory:

```bash
mkdir -p certs
chmod 700 certs
```

Issue a certificate using standalone HTTP-01 validation.
Ensure TCP port 80 is reachable from the internet and not occupied by another service.

```bash
~/.acme.sh/acme.sh --issue --standalone -d YOUR_DOMAIN
```

Install the certificate:

```bash
~/.acme.sh/acme.sh --install-cert -d YOUR_DOMAIN \
  --key-file "$(pwd)/certs/YOUR_DOMAIN.key" \
  --fullchain-file "$(pwd)/certs/fullchain.cer"
```

Replace `YOUR_DOMAIN` with the value configured in `.env`.

Start Naive Terminator only after the certificate files have been installed:

```bash
./naive_terminator init
./naive_terminator start
```

**Renewal:** acme.sh renews certificates automatically, but standalone validation requires port 80 to be available.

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

```bash
./naive_terminator validate
./naive_terminator start
./naive_terminator stop
./naive_terminator restart
./naive_terminator status
./naive_terminator logs
./naive_terminator update
./naive_terminator down
```

`down` removes the container but preserves the local `data/` and
`config/caddy/` directories.

## Limitations

- All modes carry TCP streams only.
- Upstream mode uses one fixed TCP destination per instance.
- Relay mode requires a reachable SOCKS5 server.
- Relay mode initially supports SOCKS5 without authentication.
- Relay mode does not implement SOCKS5 UDP ASSOCIATE.
