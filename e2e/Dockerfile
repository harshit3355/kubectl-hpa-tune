# The e2e app is built outside (e2e/run.sh: CGO_ENABLED=0 go build -trimpath).
# distroless/static:nonroot, pinned by digest.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY dist/app-linux-amd64 /app
USER 65532:65532
ENTRYPOINT ["/app"]
