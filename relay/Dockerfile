FROM rust:1-slim-trixie@sha256:648b05472b9189b9bb4b603cf9bc5d116a8fdd868e5ec1f34430a908366aa63c AS build
WORKDIR /relay
COPY Cargo.toml Cargo.lock ./
COPY src ./src
RUN cargo build --locked --release

FROM gcr.io/distroless/cc-debian13:nonroot@sha256:147226966a55b5d45e282d5c504872f2b0abcc2ef2a3a7eba44f8e175f872bdd
COPY --from=build /relay/target/release/blabbrr-relay /blabbrr-relay
USER 65532:65532
ENTRYPOINT ["/blabbrr-relay"]
