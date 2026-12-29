FROM docker.io/library/golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" \
    -o /out/easyfile-backend ./cmd/easyfile-backend

FROM scratch
COPY --from=build /out/easyfile-backend /easyfile-backend
USER 65532:65532
ENV HOME=/srv/data XDG_CONFIG_HOME=/state/config XDG_STATE_HOME=/state/state \
    XDG_RUNTIME_DIR=/state/run XDG_DATA_HOME=/state/data TMPDIR=/state GOMEMLIMIT=64MiB
EXPOSE 13279/tcp
ENTRYPOINT ["/easyfile-backend"]
CMD ["serve", "--listen"]
