# Every machine of the lab mounts this folder, but only datasrv serves the log.
if [ "$(hostname)" = datasrv ]; then
	cp /seed/app.log /srv/app.log
fi
