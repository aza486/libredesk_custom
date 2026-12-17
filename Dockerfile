FROM alpine:3.24.4

# Install necessary packages
RUN apk --no-cache upgrade && \
    apk --no-cache add ca-certificates tzdata

# Set working directory
WORKDIR /libredesk

# Build with `make build` first. The resulting binary contains frontend/widget
# assets, translations, schema and static templates; Go migrations are compiled in.
COPY libredesk config.sample.toml LICENSE README.md ./

# Keep the existing runtime user until non-root mounts have been tested.
RUN chmod 0755 /libredesk/libredesk

# Expose app port
EXPOSE 9000

# Start PixelDesk (binary name retained for compatibility)
CMD ["./libredesk"]
