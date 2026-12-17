# ektevalgomat — two-stage build ending in FROM scratch: built directly
# on the host (`build: .` in docker-compose.yml), no cross-compilation,
# no registry push.
#
# The builder toolchain is the shipped standard library: a scratch image
# copies the binary, so whatever Go compiled it is what runs in production.
# It sat on 1.23.12 (2025-08-06) until 2026-11-12, and govulncheck reported
# 32 reachable standard-library vulnerabilities against the newer local
# toolchain while production ran a line that has had no security patches
# since Go 1.25. Pin the patch, not the line, and check the pin with
# `govulncheck -mode=binary` on a built binary: that measures the artefact,
# where `govulncheck ./...` measures whichever toolchain happens to be on
# the developer's PATH.
#
# Derive the digest without Docker, from the registry itself:
#   TOKEN=$(curl -s "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/golang:pull" | jq -r .token)
#   curl -sI -H "Authorization: Bearer $TOKEN" \
#     -H "Accept: application/vnd.oci.image.index.v1+json" \
#     https://registry-1.docker.io/v2/library/golang/manifests/1.27.4-alpine \
#     | grep -i docker-content-digest
#
# Everything — statement/party/evidence YAML, HTML templates, CSS, JS —
# is go:embed'd into the binary at compile time (see internal/data/loader.go
# and web/embed.go). The final image carries the binary and an empty
# /data directory for the metrics volume. No shell, no package manager,
# and no libc. The one external dependency
# (gopkg.in/yaml.v3, for parsing the evidence tree) is resolved from
# go.sum in the builder stage only — never present in the final image.

FROM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
# Two tests read the contribution files rather than the code: the guard
# that every prefilled issue link names a template that exists
# (.github/ISSUE_TEMPLATE/*.md) and the guard that CONTRIBUTING.md names
# every gate. Without them here, `go test ./...` fails inside the image
# while passing in CI, which is how this line came to exist: the deploy
# on 2026-10-23 failed the build with "CONTRIBUTING.md is the front door
# for a contributor: no such file". They are copied for the test stage
# only; the final image is FROM scratch and carries the one binary.
COPY .github ./.github
COPY CONTRIBUTING.md ./
# The same trap, one level up: TestDocsStateTheRealCounts parses the
# numbers out of README.md and docs/roadmap.md so prose cannot drift from
# the dataset. It was written after finding the README claiming 613
# evidence files against 615, 53 fully coded statements against 54, and
# the roadmap two statements behind. Without these two files the test
# fails inside the image only, which is the failure this comment exists
# to stop repeating.
COPY README.md ./
COPY docs ./docs
# And the trap a third time, from the other direction: the programmes the
# site quotes from are kept as files, and TestArchivedProgrammesMatchYAML
# reads them to prove the hash published on /partier still matches the
# document the quotes came from. Without this line that test fails inside
# the image while passing in CI, which would have turned every deploy red
# after merge. ~23 MB in the builder stage only; the final image is FROM
# scratch and carries the one binary, so nothing here ships.
COPY research/raw/programs ./research/raw/programs
# Evidence YAML is parsed at package initialization — a malformed file is
# a build-time bug. Run the focused test before producing an image so the
# currently-running public site is never replaced by one that can't even
# load its own dataset.
RUN go test ./...
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server
RUN install -d -m 0755 -o 65532 -g 65532 /out/data

FROM scratch
COPY --from=builder /out/server /server
COPY --from=builder --chown=65532:65532 /out/data /data
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/server"]
