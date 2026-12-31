FROM golang:1.27.3-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /environment ./cmd/server

FROM alpine:3.22.1
RUN apk add --no-cache ca-certificates
COPY --from=build /environment /usr/local/bin/environment
RUN mkdir /var/lib/environment && chown 65532:65532 /var/lib/environment
ENV ENVIRONMENT_LEDGER_DIR=/var/lib/environment
USER 65532:65532
EXPOSE 8081 9091
ENTRYPOINT ["/usr/local/bin/environment"]
