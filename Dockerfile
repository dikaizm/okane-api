FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go schema.sql ./
COPY assets ./assets
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /okane .

FROM alpine:3.22
# poppler-utils: pdfinfo / pdftotext / pdftoppm for the publication worker
RUN apk add --no-cache poppler-utils ca-certificates tzdata \
 && adduser -D -u 10001 okane && mkdir /data && chown okane /data
COPY --from=build /okane /usr/local/bin/okane
USER okane
ENV DATA_DIR=/data PORT=8090
VOLUME /data
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8090/api/health || exit 1
ENTRYPOINT ["okane"]
