#!/bin/sh
# Depois de remover. Os backups (/var/backups/coruja-agent e as pastas escolhidas no painel) NUNCA são apagados.
# deb "purge": apaga a configuração e a credencial do agente (no painel, ele precisa ser matriculado de novo).
set -e
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
fi
if [ "$1" = purge ]; then
	rm -rf /etc/coruja-agent /var/lib/coruja-agent
fi
exit 0
