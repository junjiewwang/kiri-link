FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder
ARG TARGETPLATFORM
ARG BUILDPLATFORM
# release builds pass the tag; local builds pass the short commit SHA.
ARG VERSION=dev
WORKDIR /build
ENV GOPROXY=https://goproxy.cn
ADD . /build/
RUN CGO_ENABLED=0 GOARCH=${TARGETPLATFORM:6:5} GOOS=linux go build -ldflags "-s -w -X main.version=${VERSION}" -tags netgo -o kiri-link-vm .

FROM alpine:3.22
RUN  apk add --no-cache iptables && rm -rf /var/cache/apk/*
COPY --from=builder /build/kiri-link-vm /usr/bin/
CMD [ "kiri-link-vm" ]