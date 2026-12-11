ARG GDAG_IMAGE
ARG QUANTUMDAGMINER_IMAGE

FROM ${GDAG_IMAGE} as gdag
FROM ${QUANTUMDAGMINER_IMAGE} as gdagminer

FROM golang:1.19-alpine

RUN mkdir -p /go/src/github.com/QuantumDAG/GDAG

WORKDIR /go/src/github.com/QuantumDAG/GDAG

RUN apk add bash build-base git

COPY go.mod .
COPY go.sum .

RUN go mod download

COPY . .

COPY --from=gdag /app/ /app/
COPY --from=gdagminer /app/ /app/
ENV PATH="/app:${PATH}"

WORKDIR /go/src/github.com/QuantumDAG/GDAG/stability-tests

RUN go install ./...

ENTRYPOINT ["./run/run.sh"]