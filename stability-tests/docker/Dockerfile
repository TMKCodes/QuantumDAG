ARG QDAG_IMAGE
ARG QUANTUMDAGMINER_IMAGE

FROM ${QDAG_IMAGE} as qdag
FROM ${QUANTUMDAGMINER_IMAGE} as qdagminer

FROM golang:1.19-alpine

RUN mkdir -p /go/src/github.com/QuantumDAG/QDAG

WORKDIR /go/src/github.com/QuantumDAG/QDAG

RUN apk add bash build-base git

COPY go.mod .
COPY go.sum .

RUN go mod download

COPY . .

COPY --from=qdag /app/ /app/
COPY --from=qdagminer /app/ /app/
ENV PATH="/app:${PATH}"

WORKDIR /go/src/github.com/QuantumDAG/QDAG/stability-tests

RUN go install ./...

ENTRYPOINT ["./run/run.sh"]