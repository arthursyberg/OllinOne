# A stand-in for cloudflared in Seam 1 tests. Build context is this folder,
# holding the binary the harness built beforehand as ./cloudflared.
FROM scratch
COPY cloudflared /cloudflared
USER 65532:65532
ENTRYPOINT ["/cloudflared"]
