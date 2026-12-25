# OpenCloud from the unmodified pinned source, without its web UI and login page
# (ADR-005, ADR-012). Both are built by separate steps that are left out here; the
# server compiles without them. For the S3 storage driver only: the posix driver
# needs more tools in the image.
FROM golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
ARG OPENCLOUD_VERSION=9.1.2
ARG OPENCLOUD_COMMIT=0cb3d0a98f89af18cb05af1938a1f1ee31333873
RUN apk add --no-cache git
WORKDIR /src
RUN git init -q . \
 && git fetch -q --depth 1 https://github.com/opencloud-eu/opencloud.git "$OPENCLOUD_COMMIT" \
 && git checkout -q FETCH_HEAD \
 && test "$(git rev-parse HEAD)" = "$OPENCLOUD_COMMIT"
WORKDIR /src/opencloud
RUN --mount=type=cache,target=/root/.cache/go-build \
    P=github.com/opencloud-eu/opencloud/pkg; CGO_ENABLED=0 go build -trimpath -tags netgo,disable_crypt \
    -ldflags "-s -w -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=warn \
      -X $P/version.Edition=stable -X $P/version.Tag=$OPENCLOUD_VERSION -X $P/version.String=$OPENCLOUD_VERSION \
      -X $P/config/defaults.BaseDataPathType=path -X $P/config/defaults.BaseDataPathValue=/var/lib/opencloud \
      -X $P/config/defaults.BaseConfigPathType=path -X $P/config/defaults.BaseConfigPathValue=/etc/opencloud" \
    -o /out/opencloud ./cmd/opencloud
# Licence and notice texts have to accompany the binary.
WORKDIR /src
RUN mkdir -p /out/licences && cp LICENSE /out/licences/ \
 && find vendor -type f \( -iname 'licen[sc]e*' -o -iname 'notice*' -o -iname 'copying*' \) ! -name '*.go' \
    -exec cp --parents {} /out/licences \; \
 && test -z "$(git status --porcelain)"

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
ARG OPENCLOUD_VERSION=9.1.2
ARG OPENCLOUD_COMMIT=0cb3d0a98f89af18cb05af1938a1f1ee31333873
LABEL org.opencontainers.image.source="https://github.com/opencloud-eu/opencloud" \
      org.opencontainers.image.version="$OPENCLOUD_VERSION" \
      org.opencontainers.image.revision="$OPENCLOUD_COMMIT"
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates mailcap \
 && adduser -D -u 1000 -h /var/lib/opencloud opencloud \
 && install -d -o 1000 -g 1000 -m 0750 /etc/opencloud /var/lib/opencloud
COPY --from=build /out/opencloud /usr/bin/opencloud
COPY --from=build /out/licences /usr/share/licenses/opencloud
USER 1000
EXPOSE 9200
ENTRYPOINT ["/usr/bin/opencloud"]
CMD ["server"]
