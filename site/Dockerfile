FROM caddy:2.11-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 AS builder

RUN setcap -r /usr/bin/caddy

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=builder /usr/bin/caddy /usr/bin/caddy

COPY install.sh index.html site.css site.js /srv/
COPY privacy/ /srv/privacy/
COPY assets/ /srv/assets/
COPY screenshots/showcase/ /srv/screenshots/showcase/

USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/bin/caddy"]
CMD ["file-server", "--listen", ":8080", "--root", "/srv"]
