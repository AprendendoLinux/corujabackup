// Coruja Backup · site: botão "Copiar" nos blocos de comando e o gerador do comando de instalação do agente.
// Tudo acontece no navegador: o token colado no gerador não é enviado a lugar nenhum. Sem JavaScript, a página continua
// completa (só sem os botões e sem o gerador).
(function () {
  'use strict';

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

  // menu do celular: escolher um item fecha o menu (nos links para a própria página, ele ficaria aberto por cima)
  var menu = document.getElementById('menu-abre');
  if (menu) Array.prototype.forEach.call(document.querySelectorAll('header.top nav a'), function (a) {
    a.addEventListener('click', function () { menu.checked = false; });
  });

  // ------------------------------------------------------------------ gerador
  // O comando (token e porta no coruja-agent.conf + reinício) só aparece depois de "Gerar comando". Mudou um campo? Ele
  // some até gerar de novo (nunca fica na tela um comando que não é o dos campos).
  var g = document.getElementById('gerador');
  if (!g) return;
  var token = document.getElementById('g-token'), porta = document.getElementById('g-porta'), botao = document.getElementById('g-gerar'),
    erro = document.getElementById('g-erro'), resultado = document.getElementById('g-resultado'), saida = document.getElementById('g-saida'),
    lembrete = document.getElementById('g-lembrete');
  g.hidden = false;

  // só o que é seguro dentro do comando: letras, números, ponto, hífen e sublinhado (nada de aspas, espaços, ; | $ ...)
  var TOKEN_RE = /^[A-Za-z0-9._-]{8,400}$/;

  function texto(classe, t) {
    var el = document.createElement('span');
    if (classe) el.className = classe;
    el.textContent = t;
    return el;
  }
  function esconder() { resultado.hidden = true; erro.textContent = ''; }
  function gerar() {
    var t = token.value.trim(), p = porta.value.trim(), pn = Number(p), problemas = [];
    if (!t) problemas.push('cole o token de matrícula gerado no painel');
    else if (!TOKEN_RE.test(t)) problemas.push('o token tem caracteres que não fazem parte de um token (espaço, aspas, ponto e vírgula...): copie de novo do painel');
    if (!(/^\d{1,5}$/.test(p) && pn >= 1 && pn <= 65535)) problemas.push('a porta precisa ser um número de 1 a 65535');
    if (problemas.length) {
      resultado.hidden = true;
      erro.textContent = 'Confira: ' + problemas.join('; ') + '.';
      return;
    }
    erro.textContent = '';
    var P = String(pn);
    while (saida.firstChild) saida.removeChild(saida.firstChild);
    saida.appendChild(texto('', "sudo sed -i -e 's|^TOKEN=.*|TOKEN=" + t + "|' -e 's|^PORTA=.*|PORTA=" + P + "|' /etc/coruja-agent/coruja-agent.conf"));
    saida.appendChild(document.createTextNode('\n'));
    saida.appendChild(texto('k', 'sudo systemctl restart coruja-agent'));
    saida.appendChild(document.createTextNode('\n'));
    saida.appendChild(texto('c', '# firewall (se a máquina usar firewalld ou ufw): libera a porta do agente'));
    saida.appendChild(document.createTextNode('\n'));
    saida.appendChild(texto('', 'if sudo firewall-cmd --state >/dev/null 2>&1; then sudo firewall-cmd --permanent --add-port=' + P + '/tcp && sudo firewall-cmd --reload; elif sudo env LC_ALL=C ufw status 2>/dev/null | grep -q "Status: active"; then sudo ufw allow ' + P + '/tcp; fi'));
    while (lembrete.firstChild) lembrete.removeChild(lembrete.firstChild);
    lembrete.appendChild(texto('', '⚠ O comando já libera a porta '));
    var b = document.createElement('b'); b.textContent = P + '/tcp'; lembrete.appendChild(b);
    lembrete.appendChild(texto('', ' no firewalld ou no ufw. Se houver outro firewall ou um redirecionamento de portas no caminho, libere-a nele também: é por ela que o Server conecta no agente.'));
    resultado.hidden = false;
  }
  botao.addEventListener('click', gerar);
  [token, porta].forEach(function (el) {
    el.addEventListener('keydown', function (e) { if (e.key === 'Enter') { e.preventDefault(); gerar(); } });
    el.addEventListener('input', esconder);
  });
})();
