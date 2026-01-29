FROM alpine:latest

# Add ca-certificates for HTTPS requests
RUN apk --no-cache add ca-certificates

# Copy the scheduler binary to the correct location
COPY cmio-scheduler /usr/local/bin/cmio-scheduler

# Make it executable
RUN chmod +x /usr/local/bin/cmio-scheduler

# Set the entrypoint
ENTRYPOINT ["/usr/local/bin/cmio-scheduler"]
