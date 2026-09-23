FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod .
COPY main.go .
RUN go build -o policy-verifier .

FROM alpine:3.19
WORKDIR /app
COPY --from=builder /app/policy-verifier .
EXPOSE 8081
CMD ["./policy-verifier"]
