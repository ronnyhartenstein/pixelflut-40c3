FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod *.go index.html app.js ./
RUN CGO_ENABLED=0 go build -o /pixelflut .

FROM scratch
COPY --from=build /pixelflut /pixelflut
# Inside the container; compose publishes the port on localhost only.
ENV LISTEN=:8080
ENTRYPOINT ["/pixelflut"]
