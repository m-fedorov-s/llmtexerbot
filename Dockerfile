# ── Stage 1: Build the Go binary ─────────────────────────────────────────────
FROM golang:1.25-bookworm AS builder

WORKDIR /app

# Cache dependency downloads separately from source compilation.
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the source and build.
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o bot ./cmd/bot/main.go

# ── Stage 2: Runtime image with TeX Live ──────────────────────────────────────
FROM debian:bookworm-slim

# Install LaTeX toolchain and image conversion utilities.
RUN apt-get update && apt-get install -y --no-install-recommends \
    texlive-latex-base \
    texlive-latex-extra \
    texlive-fonts-recommended \
    dvipng \
    imagemagick \
    ghostscript \
    ca-certificates \
    texlive-lang-cyrillic \
    && rm -rf /var/lib/apt/lists/*

# ImageMagick ships with a restrictive policy that blocks PDF conversion.
# Patch it to allow PDF/PS/EPS processing needed for LaTeX → PNG.
RUN find /etc/ImageMagick-* -name policy.xml -exec sed -i 's/rights="none" pattern="PDF"/rights="read|write" pattern="PDF"/' {} \;

# Security: run as a non-root user.
RUN useradd --create-home --shell /bin/bash botuser

WORKDIR /home/botuser/app

# Copy the statically-linked binary from the builder stage.
COPY --from=builder /app/bot ./bot

# Ensure the binary is executable by botuser.
RUN chown botuser:botuser ./bot

USER botuser

CMD ["./bot"]
