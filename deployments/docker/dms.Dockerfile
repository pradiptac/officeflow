# Build context: services/dms
FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# The program for backups, with the tools of PostgreSQL. The user can read the volumes of OpenCloud.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS backup
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates postgresql17-client \
 && adduser -D -H -u 1000 backup
COPY --from=build /out/backup /backup
USER 1000
ENTRYPOINT ["/backup"]

# No shell and no package manager.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/ /
USER 65532:65532
CMD ["/api"]
