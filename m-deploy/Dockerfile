# One image recipe for every Go binary of the root module (the m-* and c-* services) — pick it with
# --build-arg SERVICE=<package dir>, e.g. m-management/cmd/management-service or
# c-config-distributor/cmd/waf-config-distributor. metap's own binaries (cmd/outbox-publisher) are
# built from the released module with MODULE=metap.
#
# Build context must be the metap-org ROOT (docker-compose.yml uses `context: ../../`): the repo is
# copied in as waap/. metap itself is not copied: go.mod pins a released version, fetched through
# the module proxy. The root .dockerignore keeps node_modules/target/.git out of the context.
FROM golang:1.26 AS build
WORKDIR /workspace
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
COPY waap/go.mod waap/go.sum waap/
RUN cd waap && go mod download
COPY waap/ waap/
# MODULE is where the package lives: waap (default), or metap for the platform's own binaries
# (cmd/outbox-publisher), installed at METAP_VERSION (default: the version go.mod pins).
ARG MODULE=waap
ARG SERVICE
ARG METAP_VERSION=
RUN test -n "$SERVICE" && \
    if [ "$MODULE" = metap ]; then \
      v="${METAP_VERSION:-$(cd waap && go list -m -f '{{.Version}}' github.com/metap-org/metap)}"; \
      GOBIN=/out go install -trimpath "github.com/metap-org/metap/${SERVICE}@${v}" && \
      mv "/out/$(basename "$SERVICE")" /out/app; \
    else \
      cd waap && go build -trimpath -o /out/app "./${SERVICE}"; \
    fi

FROM alpine:3
COPY --from=build /out/app /usr/local/bin/app
ENTRYPOINT ["/usr/local/bin/app"]
