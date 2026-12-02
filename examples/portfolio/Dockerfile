# The example's image: the portfolio command, and beside it the pgmandate
# command it runs as Maya would (plan, apply, agent token). The pgmandate
# binary is copied from the image the compose file builds for the server,
# so both are the same build.
#
# Built from the repository's root, as examples/portfolio/compose.yaml does:
#   docker build -f examples/portfolio/Dockerfile --build-context pgmandate=docker-image://<pgmandate image> .
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -o /portfolio ./examples/portfolio/cmd/portfolio

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=pgmandate /pgmandate /pgmandate
COPY --from=build /portfolio /portfolio
EXPOSE 8600
ENTRYPOINT ["/portfolio"]
