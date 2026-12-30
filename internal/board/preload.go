package board

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

// preloadJS is dynamically served at /preload.js before first paint.
// It:
//  1. Reads ?theme=dark|light and sets data-theme + CSS variables on :root
//     before first paint to prevent white flash.
//  2. Implements window.sidecar.ui.toggleConversation(id) to call
//     window.parent.postMessage({ type: "bridgeswarm:open-thread", threadId: id }, "*")
//     for side-chat-style thread opening in T3.
const preloadJS = `(function () {
  var DARK_TOKENS = {
    '--background': '#0c0c0e',
    '--card': '#141418',
    '--secondary': '#1d1d22',
    '--muted': '#18181c',
    '--foreground': '#ececef',
    '--secondary-foreground': '#c4c4cc',
    '--muted-foreground': '#8f8f99',
    '--placeholder': '#666670',
    '--border': 'rgba(255,255,255,0.09)',
    '--card-border': 'rgba(255,255,255,0.12)',
    '--primary': '#60a5fa',
    '--primary-foreground': '#09090b',
    '--error': '#f87171'
  };

  var LIGHT_TOKENS = {
    '--background': '#f7f7f8',
    '--card': '#ffffff',
    '--secondary': '#e6e7e9',
    '--muted': '#eff0f1',
    '--foreground': '#1d1f21',
    '--secondary-foreground': '#3d4348',
    '--muted-foreground': '#5d676f',
    '--placeholder': '#9da5ab',
    '--border': 'rgba(0,0,0,0.08)',
    '--card-border': 'rgba(0,0,0,0.10)',
    '--primary': '#007acc',
    '--primary-foreground': '#ffffff',
    '--error': '#cb3d3d'
  };

  function applyTheme(theme) {
    try {
      var r = document.documentElement;
      if (!r) return;
      if (theme === 'dark') {
        r.dataset.theme = 'dark';
        r.style.colorScheme = 'dark';
        for (var dk in DARK_TOKENS) {
          if (Object.prototype.hasOwnProperty.call(DARK_TOKENS, dk)) {
            r.style.setProperty(dk, DARK_TOKENS[dk]);
          }
        }
      } else if (theme === 'light') {
        r.dataset.theme = 'light';
        r.style.colorScheme = 'light';
        for (var lk in LIGHT_TOKENS) {
          if (Object.prototype.hasOwnProperty.call(LIGHT_TOKENS, lk)) {
            r.style.setProperty(lk, LIGHT_TOKENS[lk]);
          }
        }
      }
    } catch (e) {}
  }

  var conversationId = '';
  try {
    var params = new URLSearchParams(window.location.search || '');
    var theme = params.get('theme');
    if (theme === 'dark' || theme === 'light') {
      applyTheme(theme);
    } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
      applyTheme('dark');
    }
    conversationId = params.get('conversationId') || '';
  } catch (e) {}

  window.addEventListener('message', function (ev) {
    try {
      var d = ev && ev.data;
      if (d && d.type === 'bridgeswarm:set-theme' && (d.theme === 'dark' || d.theme === 'light')) {
        applyTheme(d.theme);
      }
    } catch (e) {}
  });

  function emitToast(message) {
    try {
      window.dispatchEvent(new CustomEvent('bridgeswarm:toast', { detail: { message: message } }));
    } catch (e) {}
  }

  window.sidecar = {
    conversationId: conversationId,
    ui: {
      toggleConversation: function (id) {
        if (!id) return;
        var tid = String(id);
        try {
          if (window.parent && window.parent !== window) {
            window.parent.postMessage({ type: 'bridgeswarm:open-thread', threadId: tid }, '*');
            emitToast('Opened thread request sent');
            return;
          }
          var shortId = tid.length > 14 ? tid.slice(0, 14) + '…' : tid;
          if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
            navigator.clipboard.writeText(tid).then(
              function () {
                emitToast('Copied thread ID ' + shortId + ' — open inside T3 SwarmPanel for side-by-side view');
              },
              function () {
                emitToast('Thread ID ' + shortId + ' — open inside T3 SwarmPanel for side-by-side view');
              }
            );
          } else {
            emitToast('Thread ID ' + shortId + ' — open inside T3 SwarmPanel for side-by-side view');
          }
        } catch (e) {}
      },
      toggleAuxPane: function (opts) {
        try {
          if (window.parent && window.parent !== window && opts) {
            window.parent.postMessage({ type: 'bridgeswarm:open-aux', options: opts }, '*');
          }
        } catch (e) {}
      }
    }
  };
})();
`

var preloadETag = func() string {
	sum := sha256.Sum256([]byte(preloadJS))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}()

func (s *Server) handlePreload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("ETag", preloadETag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == preloadETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(preloadJS))
	}
}
