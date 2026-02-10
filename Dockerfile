FROM golang:1.22-alpine AS build
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/zoomer ./cmd/server

FROM gcr.io/distroless/base-debian12
WORKDIR /app
COPY --from=build /out/zoomer /app/zoomer
COPY --from=build /src/web /app/web

EXPOSE 8080
ENTRYPOINT ["/app/zoomer"]
