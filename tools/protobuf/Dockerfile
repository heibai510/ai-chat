FROM quay.io/0voice/golang:1.20

RUN apt-get update \
    && apt-get install -y --no-install-recommends protobuf-compiler \
    && rm -rf /var/lib/apt/lists/*

ENV GOBIN=/usr/local/bin
ENV GOPROXY=https://goproxy.cn,direct

RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.28.1

RUN go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.2.0

COPY generate.sh /usr/local/bin/generate-chat-proto

RUN chmod +x /usr/local/bin/generate-chat-proto

WORKDIR /work

ENTRYPOINT ["generate-chat-proto"]
