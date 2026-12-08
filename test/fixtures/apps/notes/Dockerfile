# The fixture App's image. Build context is this folder, holding the
# binary the harness built beforehand as ./notes (linux, CGO_ENABLED=0).
# FIXTURE_MODE=crash builds a variant that writes a note, then exits
# before it ever passes its health check.
FROM scratch
ARG FIXTURE_MODE=ok
ENV FIXTURE_MODE=${FIXTURE_MODE}
COPY notes /notes
# The folder its storage area is mounted at, owned by its user: a fresh
# volume copies it, owner included, so the App can write there.
COPY --chown=65534:65534 files /data/files
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/notes"]
