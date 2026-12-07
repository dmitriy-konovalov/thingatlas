FROM golang:1.27-alpine AS build
WORKDIR /src
COPY testclient/go.mod ./
COPY testclient/main.go ./
RUN CGO_ENABLED=0 go build -o /out/testclient .

FROM alpine:3.22
RUN apk --no-cache add ca-certificates wget
COPY --from=build /out/testclient /usr/local/bin/testclient
ENTRYPOINT ["/usr/local/bin/testclient"]
