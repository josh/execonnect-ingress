FROM golang:1-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o execonnect-ingress .

FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /app/execonnect-ingress /usr/local/bin/

LABEL org.opencontainers.image.source="https://github.com/josh/execonnect-ingress"
LABEL org.opencontainers.image.description="Publish Kubernetes Ingresses as exe.dev execonnect endpoints"
LABEL org.opencontainers.image.licenses="MIT"

USER 65532:65532

ENTRYPOINT ["execonnect-ingress"]
