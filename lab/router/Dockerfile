FROM rq-box:local
COPY backend /tmp/backend
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends iptables \
 && update-alternatives --set iptables /usr/sbin/iptables-$(tr -d '[:space:]' < /tmp/backend) \
 && rm -rf /var/lib/apt/lists/* /tmp/backend
