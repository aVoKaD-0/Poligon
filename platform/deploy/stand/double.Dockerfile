FROM golang:1.27.2-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /contract-double ./cmd/contract-double
FROM alpine:3.22.1
USER 65532:65532
COPY --from=build /contract-double /usr/local/bin/contract-double
ENTRYPOINT ["contract-double"]
