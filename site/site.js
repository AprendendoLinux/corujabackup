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
  // Os comandos só aparecem depois de "Gerar comandos", com o token e a porta conferidos. Mudou algum campo? Somem de
  // novo até gerar outra vez (nunca fica na tela um comando que não é o dos campos).
  var g = document.getElementById('gerador');
  if (!g) return;
  var sis = document.getElementById('g-sis'), token = document.getElementById('g-token'), porta = document.getElementById('g-porta'),
    instalar = document.getElementById('g-instalar'), botao = document.getElementById('g-gerar'), erro = document.getElementById('g-erro'),
    resultado = document.getElementById('g-resultado'), saida = document.getElementById('g-saida'), lembrete = document.getElementById('g-lembrete');
  g.hidden = false;

  // o que vai para o comando é conferido antes: nada de aspas, espaços ou caracteres que o shell interprete
  var TOKEN_RE = /^cb1\.[A-Za-z0-9._-]{10,400}$/;

  function linha(classe, texto) {
    var s = document.createElement('span');
    if (classe) s.className = classe;
    s.textContent = texto;
    return s;
  }
  function esconder() { resultado.hidden = true; }
  function gerar() {
    var t = token.value.trim(), p = porta.value.trim(), pn = Number(p), problemas = [];
    if (!t) problemas.push('cole o token de matrícula gerado no painel');
    else if (!TOKEN_RE.test(t)) problemas.push('o token não parece um token do Coruja (começa com cb1. e não tem espaços): copie de novo do painel');
    if (!(/^\d{1,5}$/.test(p) && pn >= 1 && pn <= 65535)) problemas.push('a porta precisa ser um número de 1 a 65535');
    if (problemas.length) {
      erro.textContent = 'Confira: ' + problemas.join('; ') + '.';
      esconder();
      return;
    }
    erro.textContent = '';
    var deb = sis.value === 'deb', P = String(pn), n = 1, out = [];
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
    cmd("sudo sed -i -e 's|^TOKEN=.*|TOKEN=" + t + "|' -e 's|^PORTA=.*|PORTA=" + P + "|' /etc/coruja-agent/coruja-agent.conf");
    cmd('sudo systemctl restart coruja-agent', true);
    while (saida.firstChild) saida.removeChild(saida.firstChild);
    out.forEach(function (el, k) { if (k) saida.appendChild(document.createTextNode('\n')); saida.appendChild(el); });
    lembrete.textContent = '';
    lembrete.appendChild(linha('', '⚠ Lembrete: libere a porta '));
    var b = document.createElement('b'); b.textContent = P + '/tcp'; lembrete.appendChild(b);
    lembrete.appendChild(linha('', ' no firewall desta máquina, só para o IP do Server: é por ela que o Server conecta no agente.'));
    resultado.hidden = false;
  }
  botao.addEventListener('click', gerar);
  [token, porta].forEach(function (el) { el.addEventListener('keydown', function (e) { if (e.key === 'Enter') { e.preventDefault(); gerar(); } }); });
  [sis, token, porta, instalar].forEach(function (el) { el.addEventListener('input', esconder); el.addEventListener('change', esconder); });
})();
