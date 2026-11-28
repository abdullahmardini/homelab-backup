FROM docker.io/library/golang:1.27.4 AS build
WORKDIR /src

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/homelab-backup .

FROM docker.io/restic/restic:0.20.0@sha256:c6d6b4616e3980854c0cbb929c8a063549d5b61ee5ba422c0a4d3c3724b6ca91
COPY --from=build /out/homelab-backup /usr/local/bin/homelab-backup
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/homelab-backup"]
