FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG COMMAND=api
RUN CGO_ENABLED=0 go build -o /ledgerflow ./cmd/${COMMAND}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /ledgerflow /ledgerflow
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ledgerflow"]
