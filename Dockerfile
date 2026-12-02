FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS builder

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
