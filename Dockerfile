FROM golang:1.26-alpine AS connector-builder
WORKDIR /src
COPY fixed-connector/go.mod .
COPY fixed-connector/main.go .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /fixed-connector .

FROM caddy:2.11.9-builder AS caddy-builder
RUN xcaddy build \
    --with github.com/caddyserver/forwardproxy=github.com/klzgrad/forwardproxy@naive

FROM caddy:2.11.9-alpine
RUN apk add --no-cache bash

COPY --from=caddy-builder /usr/bin/caddy /usr/bin/caddy
COPY --from=connector-builder /fixed-connector /usr/local/bin/fixed-connector
COPY entrypoint.sh /entrypoint.sh
COPY site/ /srv/

RUN chmod 0755 /entrypoint.sh /usr/local/bin/fixed-connector

EXPOSE 443/tcp

ENTRYPOINT ["/entrypoint.sh"]
