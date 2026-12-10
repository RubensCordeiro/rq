#!/bin/bash
set -euo pipefail

mkdir -p /run/rq /run/sshd
# /run is not a tmpfs here, so a restarted container still has the old ready file.
rm -f /run/rq/ready

echo 'tester ALL=(player) NOPASSWD: ALL' > /etc/sudoers.d/rq-tester
if [[ ,${RQ_TESTER_SUDO:-player}, == *,root,* ]]; then
	echo 'tester ALL=(root) NOPASSWD: ALL' >> /etc/sudoers.d/rq-tester
fi
chmod 0440 /etc/sudoers.d/rq-tester

if [ -f /opt/rq/authorized_keys ] && [ -s /opt/rq/authorized_keys ]; then
	[ -f /opt/rq/ssh_host_ed25519_key ] || ssh-keygen -q -t ed25519 -N '' -f /opt/rq/ssh_host_ed25519_key
	/usr/sbin/sshd -f /opt/rq/sshd_config
	# sshd forks into the background before it binds the port.
	for _ in $(seq 100); do
		if [ -n "$(ss -H -ltn 'sport = :2222')" ]; then break; fi
		sleep 0.05
	done
	if [ -z "$(ss -H -ltn 'sport = :2222')" ]; then
		echo "rq: the Tester door did not start" >&2
		exit 1
	fi
fi

if [ -f /seed/setup.sh ]; then
	bash /seed/setup.sh
fi

touch /run/rq/ready
exec "$@"
