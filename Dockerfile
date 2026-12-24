FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build go test ./... && go vet ./... && CGO_ENABLED=0 go build -trimpath -o /hub .
RUN mkdir -m 700 /data && chown 10001:10001 /data

FROM scratch
COPY --from=build /hub /hub
COPY --from=build --chown=10001:10001 /data /data
USER 10001:10001
ENV OMANEST_DATA=/data OMANEST_LISTEN=:8787
EXPOSE 8787
ENTRYPOINT ["/hub"]
