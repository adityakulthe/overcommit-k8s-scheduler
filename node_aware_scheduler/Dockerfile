FROM alpine:latest
RUN apk --no-cache add ca-certificates
COPY node-aware-scheduler /usr/local/bin/node-aware-scheduler
RUN chmod +x /usr/local/bin/node-aware-scheduler
ENTRYPOINT ["/usr/local/bin/node-aware-scheduler"]
CMD ["--help"]
