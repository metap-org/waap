# waf-scanner with the nuclei engine. Build context is the metap-org ROOT, like m-deploy/Dockerfile
# (docker-compose.yml: `context: ../../`, `dockerfile: waap/c-scanner/Dockerfile`).
#
# nuclei and its templates are pinned (D8 of docs/delivery/management/06-may-quet-thiet-ke.md): the
# scanner never updates them at run time (-duc), so a scan is repeatable and calls nothing but its
# target. Updating is changing these two versions and rebuilding.
ARG NUCLEI_VERSION=v3.11.1
ARG NUCLEI_TEMPLATES_VERSION=v10.5.4

FROM golang:1.26 AS build
WORKDIR /workspace
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
COPY waap/go.mod waap/go.sum waap/
RUN cd waap && go mod download
COPY waap/ waap/
RUN cd waap && go build -trimpath -o /out/waf-scanner ./c-scanner/cmd/waf-scanner

FROM golang:1.26 AS nuclei
ARG NUCLEI_VERSION
ARG NUCLEI_TEMPLATES_VERSION
ENV CGO_ENABLED=0 GOTOOLCHAIN=auto
RUN GOBIN=/out go install -trimpath \
      "github.com/projectdiscovery/nuclei/v3/cmd/nuclei@${NUCLEI_VERSION}"
RUN git clone --depth 1 --branch "${NUCLEI_TEMPLATES_VERSION}" \
      https://github.com/projectdiscovery/nuclei-templates /out/nuclei-templates && \
    rm -rf /out/nuclei-templates/.git

FROM alpine:3
RUN apk add --no-cache ca-certificates && adduser -D -H scanner
COPY --from=build /out/waf-scanner /usr/local/bin/waf-scanner
COPY --from=nuclei /out/nuclei /usr/local/bin/nuclei
COPY --from=nuclei /out/nuclei-templates /opt/nuclei-templates
# nuclei writes its config and cache under $HOME; the scanner runs unprivileged.
ENV HOME=/tmp NUCLEI_TEMPLATES=/opt/nuclei-templates SCANNER_ENGINE=nuclei
USER scanner
ENTRYPOINT ["/usr/local/bin/waf-scanner"]
