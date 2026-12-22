# ts-gate: the door of a rented TorrServer (gate/, cmd/ts-gate). Built from the repository's root:
#   docker build -f install/ts-node/Dockerfile -t ts-gate .
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ts-gate ./cmd/ts-gate
COPY core ./core
COPY gate ./gate
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X kino-go/core.Version=${VERSION}" -o /ts-gate ./cmd/ts-gate

FROM alpine:3.22
RUN apk add --no-cache ca-certificates && adduser -D -u 1000 gate && mkdir /data && chown gate /data
COPY --from=build /ts-gate /usr/local/bin/ts-gate
USER gate
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["ts-gate"]
