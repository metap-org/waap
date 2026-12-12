# analytics-api image. Build context is the metap-org ROOT (compose uses `context: ../../`): the repo is copied in as
# waap/. metap (pkg/kit only) comes from go.mod's pinned version through the module proxy.
#   docker build -f waap/a-api/Dockerfile .
FROM golang:1.26 AS build
WORKDIR /workspace
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
COPY waap/a-api/go.mod waap/a-api/go.sum waap/a-api/
RUN cd waap/a-api && go mod download
COPY waap/a-api/ waap/a-api/
RUN cd waap/a-api && go build -trimpath -o /out/analytics-api ./cmd/analytics-api

FROM alpine:3
COPY --from=build /out/analytics-api /usr/local/bin/analytics-api
EXPOSE 3030
ENTRYPOINT ["/usr/local/bin/analytics-api"]
