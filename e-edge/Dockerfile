# waf-edge image. Build context must be the metap-org ROOT: go.mod has
# `replace github.com/metap-org/metap => ../../metap` (pkg/kit only).
#   docker build -f waap/e-edge/Dockerfile .
FROM golang:1.26 AS build
WORKDIR /workspace
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
COPY metap/go.mod metap/go.sum metap/
COPY waap/e-edge/go.mod waap/e-edge/go.sum waap/e-edge/
RUN cd waap/e-edge && go mod download
COPY metap/ metap/
COPY waap/e-edge/ waap/e-edge/
RUN cd waap/e-edge && go build -trimpath -o /out/waf-edge ./cmd/waf-edge

FROM alpine:3
COPY --from=build /out/waf-edge /usr/local/bin/waf-edge
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/waf-edge"]
