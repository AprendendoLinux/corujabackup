#!/bin/sh
# Monta os repositórios APT e YUM do agente (0.0.37), assinados com GPG, a partir dos pacotes .deb/.rpm das releases.
# O resultado é publicado no GitHub Pages pelo workflow "Repositório" (https://aprendendolinux.github.io/corujabackup/).
#
#   scripts/build-repo.sh <pasta-com-os-pacotes> <pasta-de-saida>
#
# Roda num Debian (o workflow usa o contêiner debian:12): precisa de gnupg, apt-utils, createrepo-c e rpm.
# Ambiente: REPO_GPG_KEY (chave privada, armored, sem senha) e REPO_URL (endereço público; padrão: o GitHub Pages).
set -eu
PKGS="${1:?pasta com os pacotes}"
OUT="${2:?pasta de saída}"
REPO_URL="${REPO_URL:-https://aprendendolinux.github.io/corujabackup}"
: "${REPO_GPG_KEY:?defina REPO_GPG_KEY com a chave privada de assinatura}"

export GNUPGHOME="$(mktemp -d)"
chmod 700 "$GNUPGHOME"
trap 'rm -rf "$GNUPGHOME"' EXIT
printf '%s\n' "$REPO_GPG_KEY" | gpg --batch --quiet --import
KEYID="$(gpg --batch --list-secret-keys --with-colons | awk -F: '/^sec/ {print $5; exit}')"
[ -n "$KEYID" ] || { echo "chave de assinatura não encontrada" >&2; exit 1; }
SIGN="gpg --batch --yes --pinentry-mode loopback --local-user $KEYID"

rm -rf "$OUT"
mkdir -p "$OUT/apt/pool/main" "$OUT/rpm/x86_64" "$OUT/rpm/aarch64"
touch "$OUT/.nojekyll"

# ---- chave pública (binária para o apt, armored para o yum)
gpg --batch --export "$KEYID" > "$OUT/coruja-backup.gpg"
gpg --batch --armor --export "$KEYID" > "$OUT/coruja-backup.asc"

# ---- APT: pool + dists/stable/main/binary-<arch>, Release assinado (InRelease e Release.gpg)
cp "$PKGS"/coruja-agent_*.deb "$OUT/apt/pool/main/"
cd "$OUT/apt"
for arch in amd64 arm64; do
	mkdir -p "dists/stable/main/binary-$arch"
	apt-ftparchive --arch "$arch" packages pool > "dists/stable/main/binary-$arch/Packages"
	gzip -9kn "dists/stable/main/binary-$arch/Packages"
done
apt-ftparchive \
	-o APT::FTPArchive::Release::Origin="Coruja Backup" \
	-o APT::FTPArchive::Release::Label="Coruja Backup" \
	-o APT::FTPArchive::Release::Suite=stable \
	-o APT::FTPArchive::Release::Codename=stable \
	-o APT::FTPArchive::Release::Architectures="amd64 arm64" \
	-o APT::FTPArchive::Release::Components=main \
	-o APT::FTPArchive::Release::Description="Coruja Backup: agente" \
	release dists/stable > dists/stable/Release
$SIGN --clearsign -o dists/stable/InRelease dists/stable/Release
$SIGN --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
cd - >/dev/null

# ---- YUM: rpm/<arch>, pacotes assinados e repodata com repomd.xml assinado
cat > "$HOME/.rpmmacros" <<EOF
%_gpg_name $KEYID
%__gpg /usr/bin/gpg
%_gpg_digest_algo sha256
EOF
# Um RPM que já está publicado (mesmo nome, mesmo cabeçalho e conteúdo, assinatura válida desta chave) é reaproveitado
# byte a byte, sem assinar de novo: a assinatura leva a data, então reassinar muda o arquivo e o SHA-256 dele, e quem
# ainda tem o índice anterior no cache do yum/dnf recebe "checksum doesn't match" ao atualizar. Só os novos são assinados.
RPMDB="$(mktemp -d)"
trap 'rm -rf "$GNUPGHOME" "$RPMDB"' EXIT
rpmkeys --dbpath "$RPMDB" --import "$OUT/coruja-backup.asc"
digest() { rpm -qp --nosignature --qf '%{SHA256HEADER} %{PAYLOADDIGEST}' "$1" 2>/dev/null || true; }
for arch in x86_64 aarch64; do
	for f in "$PKGS"/coruja-agent-*."$arch".rpm; do
		[ -e "$f" ] && cp "$f" "$OUT/rpm/$arch/"
	done
	novos=""
	for f in "$OUT/rpm/$arch/"*.rpm; do
		[ -e "$f" ] || continue
		pub="$f.publicado"
		if command -v curl >/dev/null 2>&1 && curl -fsSL --retry 2 -o "$pub" "$REPO_URL/rpm/$arch/$(basename "$f")" 2>/dev/null &&
			[ -n "$(digest "$f")" ] && [ "$(digest "$f")" = "$(digest "$pub")" ] &&
			rpmkeys --dbpath "$RPMDB" --checksig "$pub" 2>/dev/null | grep -q 'signatures OK'; then
			mv "$pub" "$f"
			echo "já publicado e assinado, reaproveitado sem mudar: $(basename "$f")"
		else
			rm -f "$pub"
			novos="$novos $f"
		fi
	done
	if [ -n "$novos" ]; then
		# shellcheck disable=SC2086 # nomes de pacote, sem espaços
		rpmsign --addsign $novos >/dev/null
	fi
	# sha256 e sem zstd: o yum do CentOS/Oracle Linux 7 lê
	createrepo_c --quiet --checksum sha256 --general-compress-type=gz "$OUT/rpm/$arch"
	$SIGN --armor --detach-sign -o "$OUT/rpm/$arch/repodata/repomd.xml.asc" "$OUT/rpm/$arch/repodata/repomd.xml"
done

# ---- configuração pronta para o yum/dnf
cat > "$OUT/coruja-backup.repo" <<EOF
[coruja-backup]
name=Coruja Backup
baseurl=$REPO_URL/rpm/\$basearch
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$REPO_URL/coruja-backup.asc
# a lista de pacotes é renovada a cada 5 minutos (o padrão do yum, de 6 a 48 horas, escondia as versões novas)
metadata_expire=300
EOF

# ---- página de entrada do repositório
cat > "$OUT/index.html" <<EOF
<!doctype html>
<html lang="pt-BR"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Coruja Backup · Repositório de pacotes</title>
<style>body{margin:0;font:16px/1.6 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:#000;color:#f4f4f5;color-scheme:dark}
main{max-width:860px;margin:0 auto;padding:32px 16px}h1{font-size:26px}h2{font-size:19px;margin-top:28px}a{color:#e3b341}
pre{background:#111114;border:1px solid #27272a;border-radius:10px;padding:14px;overflow-x:auto;font-size:13.5px}p{color:#a1a1aa}</style></head>
<body><main><h1>Coruja Backup · repositório de pacotes</h1>
<p>Repositório APT e YUM do agente do Coruja Backup (pacote <code>coruja-agent</code>), assinado com GPG. Guia completo: <a href="https://github.com/AprendendoLinux/corujabackup/blob/main/docs/INSTALACAO.md">docs/INSTALACAO.md</a>.</p>
<h2>Debian, Ubuntu, Mint e derivados</h2>
<pre>curl -fsSL $REPO_URL/coruja-backup.gpg | sudo tee /usr/share/keyrings/coruja-backup.gpg &gt;/dev/null
echo "deb [signed-by=/usr/share/keyrings/coruja-backup.gpg] $REPO_URL/apt stable main" | sudo tee /etc/apt/sources.list.d/coruja-backup.list
sudo apt-get update &amp;&amp; sudo apt-get install -y coruja-agent</pre>
<h2>Oracle Linux, AlmaLinux, Rocky, CentOS, RHEL e derivados</h2>
<pre>sudo curl -fsSLo /etc/yum.repos.d/coruja-backup.repo $REPO_URL/coruja-backup.repo
sudo yum install -y coruja-agent</pre>
<p>Depois, coloque o token e a porta em <code>/etc/coruja-agent/coruja-agent.conf</code> e rode <code>sudo systemctl restart coruja-agent</code>.
Atualizações: <code>sudo apt-get upgrade</code> / <code>sudo yum update</code>.</p>
<p>Impressão digital da chave: <code>$(gpg --batch --with-colons --fingerprint "$KEYID" | awk -F: '/^fpr/ {print $10; exit}')</code></p>
</main></body></html>
EOF
echo "repositório montado em $OUT (chave $KEYID)"
find "$OUT" -type f | sort | sed "s|^$OUT/||"
