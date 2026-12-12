# Build stage: Go version pinned to match go.mod.
FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod ./
# go.sum appears once the first module is added (task 0-02); the glob keeps
# this line valid before then.
COPY go.su[m] ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/app

# Runtime stage: just the binary and CA certificates for outbound HTTPS.
# Time zone data is embedded in the binary (time/tzdata).
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/app /app
USER 65534:65534
ENTRYPOINT ["/app"]
CMD ["serve"]
