# Stage 1: Build the Go binary
FROM golang:1.23.6-alpine AS builder

WORKDIR /workspace

# Install git and build dependencies
RUN apk add --no-cache git ca-certificates

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY main.go ./
COPY pkg/ pkg/

# Build static binary for s390x
ARG TARGETOS=linux
ARG TARGETARCH=s390x
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -a -ldflags '-extldflags "-static"' -o node-aware-scheduler main.go

# Stage 2: Minimal runtime image
FROM alpine:latest

# Install CA certificates
RUN apk --no-cache add ca-certificates

# Copy binary from builder
COPY --from=builder /workspace/node-aware-scheduler /usr/local/bin/node-aware-scheduler

# Make it executable
RUN chmod +x /usr/local/bin/node-aware-scheduler

# Run as non-root user
RUN addgroup -g 65532 -S nonroot && \
    adduser -u 65532 -S nonroot -G nonroot

USER 65532:65532

ENTRYPOINT ["/usr/local/bin/node-aware-scheduler"]
