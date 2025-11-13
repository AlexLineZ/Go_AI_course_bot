# --- build stage ---
FROM golang:1.25-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bot main.go

# --- runtime stage ---
FROM alpine:3.20
WORKDIR /app
# каталог для данных (JSON)
RUN mkdir -p /app/data && adduser -D -h /app -s /sbin/nologin appuser
COPY --from=build /app/bot /app/bot
USER appuser
ENV STORE_PATH=/app/data/conversation_store.json
ENTRYPOINT ["/app/bot"]
