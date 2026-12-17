(() => {
  'use strict';

  const bridge = window.viva;
  const mount = document.getElementById('terminal');
  const status = document.getElementById('status');
  const send = (message) => bridge.postMessage(JSON.stringify(message));

  Terminal.strings.promptLabel = '归墟内置终端输入';
  const term = new Terminal({
    allowProposedApi: true, // The Unicode width provider still uses this API in xterm 6.
    windowsPty: { backend: 'conpty' },
    cursorBlink: true,
    fontFamily: 'Cascadia Mono, Consolas, monospace',
    fontSize: 14,
    theme: { foreground: '#e8eaed', background: '#17191d', cursor: '#e8eaed' },
  });
  const fit = new FitAddon.FitAddon();
  term.loadAddon(fit);
  term.loadAddon(new Unicode11Addon.Unicode11Addon());
  term.unicode.activeVersion = '11';
  // Treat OSC 8 as handled so PTY output cannot turn plain text into clickable URLs.
  term.parser.registerOscHandler(8, () => true);
  term.open(mount);

  // Leave key processing (including Ctrl+C as ETX), paste and IME composition to xterm.
  term.onData((data) => send({ type: 'input', data }));
  // A drop outside xterm's textarea must not navigate the embedded page to a file.
  document.addEventListener('dragover', (event) => event.preventDefault());
  document.addEventListener('drop', (event) => event.preventDefault());

  bridge.onmessage = ({ data }) => {
    const message = JSON.parse(data);
    switch (message.type) {
      case 'output': {
        // Use the byte overload so UTF-8 sequences split across chunks decode correctly.
        const binary = atob(message.data);
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i++) {
          bytes[i] = binary.charCodeAt(i);
        }
        term.write(bytes, () => send({ type: 'ack' }));
        break;
      }
      case 'exit':
      case 'error':
        term.options.disableStdin = true;
        term.options.cursorBlink = false;
        status.textContent = message.type === 'exit' ? `进程已退出（${message.code}）` : message.data;
        break;
      case 'focus':
        term.focus();
        break;
      case 'theme': {
        const { foreground, background, cursor } = message;
        term.options.theme = { foreground, background, cursor };
        document.body.style.color = foreground;
        document.body.style.backgroundColor = background;
        break;
      }
    }
  };

  const fitTerminal = () => {
    if (mount.clientWidth === 0 || mount.clientHeight === 0) return;
    let size = fit.proposeDimensions();
    if (!size) {
      // xterm may have opened while the WebView slot was still hidden.
      term.resize(term.cols, term.rows);
      size = fit.proposeDimensions();
    }
    if (!size || !Number.isFinite(size.cols) || !Number.isFinite(size.rows)) return;
    // Keep the emulator and ConPTY within the same limits.
    const cols = Math.min(size.cols, 500);
    const rows = Math.min(size.rows, 300);
    const changed = cols !== term.cols || rows !== term.rows;
    if (changed) term.resize(cols, rows);
    if (changed) send({ type: 'resize', cols, rows });
  };
  // A background tab can load before it acquires a viewport. Start at xterm's
  // default dimensions; the observer resizes it when it becomes visible.
  send({ type: 'ready', cols: term.cols, rows: term.rows });
  new ResizeObserver(fitTerminal).observe(mount);
})();
