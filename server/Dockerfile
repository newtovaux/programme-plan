# syntax=docker/dockerfile:1
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/planserver ./cmd/planserver
# An empty data directory owned by the unprivileged user, to copy into the image: scratch has no shell to make one.
RUN mkdir /out/data && chown 65532:65532 /out/data

FROM scratch
COPY --from=build /out/planserver /planserver
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV DB_PATH=/data/planserver.db \
    LISTEN_ADDR=0.0.0.0:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/planserver", "healthcheck"]
ENTRYPOINT ["/planserver"]
CMD ["serve"]
