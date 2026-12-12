FROM caddy:2.11-alpine@sha256:5f5c8640aae01df9654968d946d8f1a56c497f1dd5c5cda4cf95ab7c14d58648

RUN setcap -r /usr/bin/caddy

COPY index.html site.css site.js /srv/
COPY assets/ /srv/assets/
COPY screenshots/showcase/ /srv/screenshots/showcase/

USER 65532:65532
EXPOSE 8080
CMD ["caddy", "file-server", "--listen", ":8080", "--root", "/srv"]
