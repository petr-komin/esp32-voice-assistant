# Voice server: WebSocket endpoint for the devices, speech-to-text, the agent
# and text-to-speech. The runtime image carries what the tool scripts need
# (sh, curl, jq, CA certificates) and the bundled tools in /tools.
FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /voice .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates curl jq tzdata
COPY --from=build /voice /usr/local/bin/voice
COPY tools /tools
USER 65534:65534
ENV TOOLS_DIR=/tools
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/voice"]
