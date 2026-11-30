#!/bin/sh
# Antes de remover (deb: "remove"/"upgrade"; rpm: 0 = remoção, 1 = atualização). Na atualização o serviço continua.
set -e
case "$1" in
remove | 0)
	if [ -d /run/systemd/system ]; then
		systemctl disable --now coruja-agent.service >/dev/null 2>&1 || true
	fi
	;;
esac
exit 0
