# A real rtorrent for the contract test. Build with
#   docker build --build-arg RTORRENT_VERSION=0.16.28 -t agos-rtorrent:0.16.28 test/contract
# rtorrent and libtorrent are built from the upstream release tarballs of the
# same version. The layers are ordered so that a change to rtorrent.rc or to
# the version only rebuilds what depends on it.
FROM ubuntu:24.04 AS build
ARG RTORRENT_VERSION=0.16.28
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential pkg-config autoconf automake libtool ca-certificates curl \
      libcurl4-openssl-dev libncurses-dev libssl-dev zlib1g-dev libtinyxml2-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN curl -fsSL -o lt.tgz https://github.com/rakshasa/rtorrent/releases/download/v${RTORRENT_VERSION}/libtorrent-${RTORRENT_VERSION}.tar.gz \
    && curl -fsSL -o rt.tgz https://github.com/rakshasa/rtorrent/releases/download/v${RTORRENT_VERSION}/rtorrent-${RTORRENT_VERSION}.tar.gz \
    && mkdir lt rt && tar -xzf lt.tgz -C lt --strip-components=1 && tar -xzf rt.tgz -C rt --strip-components=1
RUN cd lt && ./configure --prefix=/opt/rt --disable-debug --disable-static >/dev/null \
    && make -j"$(nproc)" >/dev/null && make install
RUN cd rt && PKG_CONFIG_PATH=/opt/rt/lib/pkgconfig ./configure --prefix=/opt/rt --disable-debug --with-xmlrpc-tinyxml2 >/dev/null \
    && make -j"$(nproc)" >/dev/null && make install

FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
# coreutils, findutils and util-linux (findmnt) are what a seedbox has.
RUN apt-get update && apt-get install -y --no-install-recommends \
      coreutils findutils util-linux procps libcurl4t64 libncurses6 libssl3t64 zlib1g libtinyxml2-10 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -m -u 1500 rt && mkdir -p /home/rt/session /data/dl && chown -R rt /home/rt /data
COPY --from=build /opt/rt /opt/rt
ENV LD_LIBRARY_PATH=/opt/rt/lib
COPY rtorrent.rc /home/rt/.rtorrent.rc
# 0.16 renamed the listening-port command; the port is never published.
ARG RTORRENT_VERSION
RUN case "$RTORRENT_VERSION" in \
      0.15.*) echo "network.port_range.set = 6999-6999" ;; \
      *) echo "network.listen.port.range.set = 6999-6999" ;; \
    esac >> /home/rt/.rtorrent.rc
USER rt
EXPOSE 5000
CMD ["/opt/rt/bin/rtorrent", "-n", "-o", "import=/home/rt/.rtorrent.rc"]
