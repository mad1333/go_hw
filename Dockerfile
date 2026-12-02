FROM golang:1.26.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /catalog ./cmd/movie-service

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /catalog /usr/local/bin/catalog
USER 65532:65532
EXPOSE 8080 9090
ENTRYPOINT ["/usr/local/bin/catalog"]
