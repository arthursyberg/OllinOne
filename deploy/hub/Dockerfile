# The Hub image. Build context is the repo root.
#
# Target `hub` (default) builds the front end and the Go binary from source.
# Target `hub-prebuilt` packages a binary built beforehand at
# `.build/hub` (linux, CGO_ENABLED=0, front end already embedded); the
# integration test harness uses it to avoid network access inside builds.

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -o /out/hub ./cmd/hub

FROM alpine:3.22 AS base
# /var/lib/ollinone/hub holds the key that encrypts Apps' secrets and the
# backup key, /var/lib/ollinone/backup the dumps waiting for a backup, and
# /run/ollinone/ssh the SSH key for repairs; a fresh volume mounted there
# takes the folder's owner and mode.
RUN adduser -D -H -u 10001 hub && mkdir /pki && chown hub /pki \
    && mkdir -p /var/lib/ollinone/hub && chown hub /var/lib/ollinone/hub && chmod 0700 /var/lib/ollinone/hub \
    && mkdir -p /var/lib/ollinone/backup && chown hub /var/lib/ollinone/backup && chmod 0700 /var/lib/ollinone/backup \
    && mkdir -p /run/ollinone/ssh && chown hub /run/ollinone/ssh && chmod 0755 /run/ollinone/ssh
USER hub
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/hub"]

FROM base AS hub-prebuilt
COPY .build/hub /usr/local/bin/hub

FROM base AS hub
COPY --from=build /out/hub /usr/local/bin/hub
