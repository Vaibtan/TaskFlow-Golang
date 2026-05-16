FROM golang:1.26.2-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /taskflow-api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /taskflow-collab ./cmd/collab && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /taskflow-worker ./cmd/worker

FROM alpine:3.22

RUN apk add --no-cache ca-certificates wget

WORKDIR /app
COPY --from=builder /taskflow-api /app/taskflow-api
COPY --from=builder /taskflow-collab /app/taskflow-collab
COPY --from=builder /taskflow-worker /app/taskflow-worker
COPY migrations ./migrations
COPY seeds ./seeds

EXPOSE 8080

# Default entrypoint is the API; the collab and worker compose services
# override `command` to run their respective binaries from this image.
CMD ["./taskflow-api"]
