FROM golang:1.26.2-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /taskflow-api ./cmd/api

FROM alpine:3.22

RUN apk add --no-cache ca-certificates

WORKDIR /app
COPY --from=builder /taskflow-api /app/taskflow-api
COPY migrations ./migrations
COPY seeds ./seeds

EXPOSE 8080

CMD ["./taskflow-api"]
