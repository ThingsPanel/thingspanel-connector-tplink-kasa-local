FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG APP=connector
RUN if [ "$APP" = "mock-service" ]; then go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/mock-service; else go build -trimpath -ldflags="-s -w" -o /out/app .; fi

FROM alpine:3.20
RUN apk add --no-cache ca-certificates && test "$(id -u nobody)" = 65534 && test "$(id -g nobody)" = 65534
COPY --from=build /out/app /app
COPY --from=build /usr/local/go/LICENSE /licenses/third-party/go-stdlib-LICENSE.txt
COPY --from=build /usr/local/go/PATENTS /licenses/third-party/go-stdlib-PATENTS.txt
COPY LICENSE NOTICE /licenses/
COPY licenses/ /licenses/third-party/
COPY LICENSE LICENSE_SCOPE.md NOTICE /licenses/thingspanel-first-party/
USER 65534:65534
EXPOSE 9001 18081
ENTRYPOINT ["/app"]
