# Builds libagno.a and its Go bindings from an agno checkout, which is the build context.
FROM rust:1-bookworm AS build

WORKDIR /src
COPY . .

RUN --mount=type=cache,target=/usr/local/rustup \
    --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/target \
    ./build/sh/build-agno.bash /libagno.a;

FROM scratch

COPY --from=build /libagno.a /
COPY --from=build /src/bindings/go/agno /bindings
