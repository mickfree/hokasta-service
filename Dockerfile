FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /hokasta ./cmd/hokasta

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /hokasta /hokasta
EXPOSE 8000
ENTRYPOINT ["/hokasta"]
CMD ["serve"]
