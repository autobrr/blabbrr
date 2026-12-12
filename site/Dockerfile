FROM caddy:2.11-alpine@sha256:5f5c8640aae01df9654968d946d8f1a56c497f1dd5c5cda4cf95ab7c14d58648 AS builder

RUN setcap -r /usr/bin/caddy

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=builder /usr/bin/caddy /usr/bin/caddy

COPY install.sh index.html site.css site.js /srv/
COPY assets/ /srv/assets/
COPY screenshots/showcase/ /srv/screenshots/showcase/

USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/bin/caddy"]
CMD ["file-server", "--listen", ":8080", "--root", "/srv"]
