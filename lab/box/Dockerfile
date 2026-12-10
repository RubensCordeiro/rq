FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
ARG SNAPSHOT
RUN printf 'Types: deb\nURIs: http://snapshot.debian.org/archive/debian/%s/\nSuites: trixie\nComponents: main\nSigned-By: /usr/share/keyrings/debian-archive-keyring.pgp\n' "$SNAPSHOT" > /etc/apt/sources.list.d/debian.sources \
 && rm -f /etc/apt/sources.list /etc/apt/sources.list.d/debian.sources.dpkg-dist \
 && echo 'Acquire::Check-Valid-Until "false";' > /etc/apt/apt.conf.d/10snapshot
COPY packages.txt /tmp/packages.txt
RUN apt-get update && DEBIAN_FRONTEND=noninteractive xargs -a /tmp/packages.txt apt-get install -y --no-install-recommends \
 && rm -rf /var/lib/apt/lists/* /tmp/packages.txt
# "*" not "!": with UsePAM off, sshd refuses a "locked" account even by key.
RUN useradd -m -u 1000 -s /bin/bash player \
 && useradd -m -u 1001 -s /bin/bash -p '*' tester \
 && echo 'player ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/player \
 && chmod 0440 /etc/sudoers.d/player
COPY --chmod=0755 opt-rq/entrypoint.sh /opt/rq/entrypoint.sh
COPY --chmod=0644 opt-rq/sshd_config /opt/rq/sshd_config
WORKDIR /home/player
ENTRYPOINT ["/opt/rq/entrypoint.sh"]
CMD ["sleep", "infinity"]
