# Build stage
FROM golang:1.24-alpine AS builder

WORKDIR /app

# Copy module and source
COPY . .

# Build the binary
RUN go build -o server .

# Final stage
FROM alpine:latest

RUN apk --no-cache add bash

WORKDIR /app

COPY --from=builder /app/server .

EXPOSE 8080

CMD ["./server"]


