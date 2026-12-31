FROM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates protobuf protobuf-dev \
    && go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.4 \
    && go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# The generated gRPC code is not committed, so a fresh clone builds it here.
RUN mkdir -p proto/docreader && protoc --proto_path=proto \
      --go_out=proto/docreader --go_opt=paths=source_relative \
      --go-grpc_out=proto/docreader --go-grpc_opt=paths=source_relative \
      docreader.proto
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/server cmd/server/main.go

FROM alpine:3.20

RUN apk add --no-cache ca-certificates curl tzdata

WORKDIR /app

COPY --from=builder /app/server .
COPY config/config.yaml ./config/config.yaml

RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app \
    && mkdir -p /app/uploads && chown -R app:app /app
USER app

EXPOSE 8080

CMD ["./server"]
