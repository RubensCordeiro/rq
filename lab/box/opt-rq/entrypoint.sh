#!/bin/bash
set -euo pipefail

mkdir -p /run/rq /run/sshd
# /run is not a tmpfs here, so a restarted container still has the old ready file.
rm -f /run/rq/ready

# On Linux /work keeps the host user's uid, so player takes that uid to write it, and tester must not share it.
if [ -d /work ]; then
	owner=$(stat -c %u /work)
	if [ "$owner" != 0 ] && [ "$owner" != "$(id -u player)" ]; then
		holder=$(getent passwd "$owner" | cut -d: -f1 || true)
		if [ "$holder" = tester ]; then
			free=2000
			while getent passwd "$free" >/dev/null; do free=$((free + 1)); done
			usermod -u "$free" tester
		elif [ -n "$holder" ]; then
			echo "rq: /work is owned by uid $owner, which is $holder in the box; give it to your own user and try again" >&2
			exit 1
		fi
		usermod -u "$owner" player
	fi
fi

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
