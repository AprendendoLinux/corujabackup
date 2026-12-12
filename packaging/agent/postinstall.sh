#!/bin/sh
# Depois de instalar ou atualizar o pacote (deb: "configure" [versão anterior]; rpm: 1 = instalação, 2 = atualização).
set -e
first=0
if [ "$1" = 1 ] || { [ "$1" = configure ] && [ -z "$2" ]; }; then
	first=1
fi
mkdir -p /etc/coruja-agent /var/lib/coruja-agent /var/backups/coruja-agent
chmod 700 /etc/coruja-agent /var/lib/coruja-agent
chmod 750 /var/backups/coruja-agent
chmod 600 /etc/coruja-agent/coruja-agent.conf
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
	systemctl enable coruja-agent.service >/dev/null 2>&1 || true
	# instalação: sobe e espera o token; atualização: reinicia com a versão nova. Com backup ou restauração em andamento
	# (0.0.72), não reinicia: o agente passa sozinho para a versão nova quando terminar.
	busy=0
	if [ "$first" = 0 ] && systemctl is-active --quiet coruja-agent.service 2>/dev/null; then
		rc=0
		CORUJA_CONFIG=/etc/coruja-agent/coruja-agent.conf /usr/bin/coruja-agent ocupado >/dev/null 2>&1 || rc=$?
		[ "$rc" = 75 ] && busy=1
	fi
	if [ "$busy" = 1 ]; then
		echo "Coruja Backup: há um backup ou uma restauração em andamento; o agente passa para a versão nova sozinho quando terminar."
	else
		systemctl restart coruja-agent.service >/dev/null 2>&1 || true
	fi
fi
if [ "$first" = 1 ]; then
	cat <<'MSG'

Coruja Backup: agente instalado (serviço coruja-agent).
  1) No painel, em Agentes › Novo agente, gere o token deste agente e coloque-o (e a porta, se não for
     a 23847) em /etc/coruja-agent/coruja-agent.conf:
       TOKEN=cb1....
       PORTA=23847
     e reinicie: sudo systemctl restart coruja-agent
  2) Libere a porta para o IP do Server:
       firewalld: sudo firewall-cmd --permanent --add-rich-rule='rule family=ipv4 source address=IP_DO_SERVER port port=23847 protocol=tcp accept' && sudo firewall-cmd --reload
       ufw:       sudo ufw allow from IP_DO_SERVER to any port 23847 proto tcp
  O Server conecta sozinho em seguida. Acompanhe: sudo journalctl -u coruja-agent -f

MSG
fi
exit 0
