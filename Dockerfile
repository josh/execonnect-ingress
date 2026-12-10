FROM golang:1.27.5-alpine3.24@sha256:b06f2e2c1335c73a9a528db388690cf5190e2d93d1352bfe962ddd2cfc21b968 AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o execonnect-ingress .

FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

COPY --from=builder /app/execonnect-ingress /usr/local/bin/
RUN execonnect-ingress version

LABEL org.opencontainers.image.source="https://github.com/josh/execonnect-ingress"
LABEL org.opencontainers.image.description="Publish Kubernetes Ingresses as exe.dev execonnect endpoints"
LABEL org.opencontainers.image.licenses="MIT"

USER 65532:65532

ENTRYPOINT ["execonnect-ingress"]
