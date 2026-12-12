# waf-edge image. Build context is the metap-org ROOT (compose uses `context: ../../`): the repo is copied in as
# waap/. metap (pkg/kit only) comes from go.mod's pinned version through the module proxy.
#   docker build -f waap/e-edge/Dockerfile .
FROM golang:1.26 AS build
WORKDIR /workspace
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
COPY waap/e-edge/go.mod waap/e-edge/go.sum waap/e-edge/
RUN cd waap/e-edge && go mod download
COPY waap/e-edge/ waap/e-edge/
RUN cd waap/e-edge && go build -trimpath -o /out/waf-edge ./cmd/waf-edge

FROM alpine:3
COPY --from=build /out/waf-edge /usr/local/bin/waf-edge
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/waf-edge"]
