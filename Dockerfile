FROM golang:1.26.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /instantwicket .

FROM gcr.io/distroless/base-debian12:nonroot
WORKDIR /app
COPY --from=build /instantwicket ./instantwicket
COPY --from=build /src/database/migrations ./database/migrations
EXPOSE 8080
ENTRYPOINT ["/app/instantwicket"]
