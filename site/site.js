// Coruja Backup · site: botão "Copiar" nos blocos de comando e o gerador do comando de instalação do agente.
// Tudo acontece no navegador: o token colado no gerador não é enviado a lugar nenhum. Sem JavaScript, a página continua
// completa (só sem os botões e sem o gerador).
(function () {
  'use strict';
  var REPO = 'https://aprendendolinux.github.io/corujabackup';

  // ------------------------------------------------------------------ copiar
  function copiar(texto) {
    if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(texto);
    return new Promise(function (ok, falha) { // http (prévia local): o jeito antigo
      var t = document.createElement('textarea');
      t.value = texto; t.setAttribute('readonly', ''); t.style.position = 'fixed'; t.style.opacity = '0';
      document.body.appendChild(t); t.select();
      try { document.execCommand('copy') ? ok() : falha(); } catch (e) { falha(e); }
      document.body.removeChild(t);
    });
  }
  function botaoCopiar(pre) {
    var bloco = document.createElement('div');
    bloco.className = 'bloco';
    pre.parentNode.insertBefore(bloco, pre);
    bloco.appendChild(pre);
    var b = document.createElement('button');
    b.type = 'button'; b.className = 'copiar'; b.textContent = 'Copiar';
    b.setAttribute('aria-label', 'Copiar os comandos');
    b.addEventListener('click', function () {
      if (pre.hasAttribute('data-incompleto')) { b.textContent = 'Preencha o token'; setTimeout(function () { b.textContent = 'Copiar'; }, 1800); return; }
      copiar(pre.textContent.replace(/\s+$/, '') + '\n').then(function () {
        b.textContent = 'Copiado!'; b.classList.add('ok');
      }, function () {
        b.textContent = 'Selecione e copie';
      }).then(function () { setTimeout(function () { b.textContent = 'Copiar'; b.classList.remove('ok'); }, 1800); });
    });
    bloco.appendChild(b);
  }
  Array.prototype.forEach.call(document.querySelectorAll('pre'), botaoCopiar);

  // ------------------------------------------------------------------ gerador
  var g = document.getElementById('gerador');
  if (!g) return;
  var sis = document.getElementById('g-sis'), token = document.getElementById('g-token'), porta = document.getElementById('g-porta'),
    ip = document.getElementById('g-ip'), instalar = document.getElementById('g-instalar'), erro = document.getElementById('g-erro'),
    saida = document.getElementById('g-saida');
  g.hidden = false;

  // o que vai para o comando é conferido antes: nada de aspas, espaços ou caracteres que o shell interprete
  var TOKEN_RE = /^cb1\.[A-Za-z0-9._-]{10,400}$/;
  var IPV4_RE = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/([12]?\d|3[0-2]))?$/;
  var IPV6_RE = /^[0-9A-Fa-f:]{2,39}(\/(\d{1,2}|1[01]\d|12[0-8]))?$/;

  function linha(classe, texto) {
    var s = document.createElement('span');
    if (classe) s.className = classe;
    s.textContent = texto;
    return s;
  }
  function gerar() {
    var t = token.value.trim(), p = porta.value.trim(), i = ip.value.trim(), deb = sis.value === 'deb', problemas = [];
    var tokOk = TOKEN_RE.test(t);
    if (t && !tokOk) problemas.push('o token não parece um token do Coruja (começa com cb1. e não tem espaços): copie de novo do painel');
    var pn = Number(p);
    var portaOk = /^\d{1,5}$/.test(p) && pn >= 1 && pn <= 65535;
    if (!portaOk) problemas.push('a porta precisa ser um número de 1 a 65535');
    var v6 = i.indexOf(':') >= 0, ipOk = !i || (v6 ? IPV6_RE.test(i) : IPV4_RE.test(i));
    if (!ipOk) problemas.push('o IP do Server não é válido (ex.: 203.0.113.10 ou 203.0.113.0/24)');
    erro.textContent = problemas.length ? 'Confira: ' + problemas.join('; ') + '.' : '';

    var P = portaOk ? String(pn) : '23847', T = tokOk ? t : 'COLE_O_TOKEN_DO_PAINEL', n = 1, out = [];
    function cab(txt) { out.push(linha('c', '# ' + (n++) + ') ' + txt)); }
    function cmd(txt, destaque) { out.push(linha(destaque ? 'k' : '', txt)); }
    if (instalar.checked) {
      cab('repositório do Coruja Backup e o pacote do agente');
      if (deb) {
        cmd('curl -fsSL ' + REPO + '/coruja-backup.gpg | sudo tee /usr/share/keyrings/coruja-backup.gpg >/dev/null');
        cmd('echo "deb [signed-by=/usr/share/keyrings/coruja-backup.gpg] ' + REPO + '/apt stable main" | sudo tee /etc/apt/sources.list.d/coruja-backup.list >/dev/null');
        cmd('sudo apt-get update && sudo apt-get install -y coruja-agent', true);
      } else {
        cmd('sudo curl -fsSLo /etc/yum.repos.d/coruja-backup.repo ' + REPO + '/coruja-backup.repo');
        cmd('sudo yum install -y coruja-agent', true);
      }
    }
    cab('token e porta em /etc/coruja-agent/coruja-agent.conf, e o serviço reiniciado');
    cmd("sudo sed -i -e 's|^TOKEN=.*|TOKEN=" + T + "|' -e 's|^PORTA=.*|PORTA=" + P + "|' /etc/coruja-agent/coruja-agent.conf");
    cmd('sudo systemctl restart coruja-agent', true);
    if (i && ipOk) {
      cab('firewall: a porta ' + P + ' liberada só para o Server (' + i + ')');
      if (deb) {
        cmd('sudo ufw allow from ' + i + ' to any port ' + P + ' proto tcp');
      } else {
        cmd("sudo firewall-cmd --permanent --add-rich-rule='rule family=" + (v6 ? 'ipv6' : 'ipv4') + ' source address=' + i + ' port port=' + P + " protocol=tcp accept'");
        cmd('sudo firewall-cmd --reload');
      }
    } else {
      cab('firewall: libere a porta ' + P + ' só para o IP do Server (informe o IP acima para gerar o comando)');
    }
    while (saida.firstChild) saida.removeChild(saida.firstChild);
    out.forEach(function (s, k) { if (k) saida.appendChild(document.createTextNode('\n')); saida.appendChild(s); });
    if (tokOk && portaOk && ipOk) saida.removeAttribute('data-incompleto'); else saida.setAttribute('data-incompleto', '');
  }
  [sis, token, porta, ip, instalar].forEach(function (el) { el.addEventListener('input', gerar); el.addEventListener('change', gerar); });
  gerar();
})();
