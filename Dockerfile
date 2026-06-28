# --- build stage ---------------------------------------------------------
FROM golang:1.26 AS build
WORKDIR /src

# Cache modules first.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO_ENABLED=0: the SQLite driver (modernc.org/sqlite) is pure Go, so we get a
# fully static binary and a tiny final image with no libc dependency.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# --- runtime stage -------------------------------------------------------
# Root-by-default distroless image. Running as root avoids a write-permission
# gotcha on the /data volume; see DESIGN.md "Hardening" for the non-root recipe.
FROM gcr.io/distroless/static-debian12
WORKDIR /
COPY --from=build /out/server /server

# Currency state lives here; mount a volume so it survives container restarts.
ENV ADDR=:8080 DB_PATH=/data/economy.db
VOLUME /data
EXPOSE 8080

ENTRYPOINT ["/server"]
