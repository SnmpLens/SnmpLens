/* ==========================================================================
   SnmpLens — project site behaviour
   --------------------------------------------------------------------------
   The theme toggle, a copy button on the code blocks, the zoom on the
   pictures, the clips, and the documentation menu following the reader.
   Everything else on this site is HTML and CSS, and should stay that way.

   Deferred, so it never blocks the first paint. The one piece that CANNOT wait
   is choosing the theme — a deferred script would paint the wrong one first and
   then correct it — so that lives inline in each page's <head>, above the
   stylesheet link. This file only takes over once there is a reader to serve.
   ========================================================================== */

(function () {
  'use strict';

  /* --- words ------------------------------------------------------------ */

  // The few words this script writes, in the page's own language. The home
  // page exists in French, German, Spanish and Chinese (fr/, de/, es/, zh/),
  // and an English "Copy" under a French heading reads as an oversight.
  // Chosen by <html lang>; anything else gets English.
  var WORDS = {
    en: { auto: 'Follow system theme', light: 'Light theme', dark: 'Dark theme', theme: 'Theme',
          copy: 'Copy', copyLabel: 'Copy this to the clipboard', copied: 'Copied',
          pressCopy: 'Press \u2318/Ctrl+C', close: 'Close', enlarge: 'Enlarge: ',
          screenshot: 'screenshot', play: 'Play this clip' },
    fr: { auto: 'Suivre le th\u00e8me du syst\u00e8me', light: 'Th\u00e8me clair', dark: 'Th\u00e8me sombre',
          theme: 'Th\u00e8me', copy: 'Copier', copyLabel: 'Copier dans le presse-papiers', copied: 'Copi\u00e9',
          pressCopy: 'Appuyez sur \u2318/Ctrl+C', close: 'Fermer', enlarge: 'Agrandir\u00a0: ',
          screenshot: 'capture d\u2019\u00e9cran', play: 'Lire cette vid\u00e9o' },
    de: { auto: 'Systemdesign folgen', light: 'Helles Design', dark: 'Dunkles Design', theme: 'Design',
          copy: 'Kopieren', copyLabel: 'In die Zwischenablage kopieren', copied: 'Kopiert',
          pressCopy: '\u2318/Strg+C dr\u00fccken', close: 'Schlie\u00dfen', enlarge: 'Vergr\u00f6\u00dfern: ',
          screenshot: 'Bildschirmfoto', play: 'Dieses Video abspielen' },
    es: { auto: 'Seguir el tema del sistema', light: 'Tema claro', dark: 'Tema oscuro', theme: 'Tema',
          copy: 'Copiar', copyLabel: 'Copiar al portapapeles', copied: 'Copiado',
          pressCopy: 'Pulse \u2318/Ctrl+C', close: 'Cerrar', enlarge: 'Ampliar: ',
          screenshot: 'captura de pantalla', play: 'Reproducir este v\u00eddeo' },
    zh: { auto: '\u8ddf\u968f\u7cfb\u7edf\u4e3b\u9898', light: '\u6d45\u8272\u4e3b\u9898', dark: '\u6df1\u8272\u4e3b\u9898', theme: '\u4e3b\u9898',
          copy: '\u590d\u5236', copyLabel: '\u590d\u5236\u5230\u526a\u8d34\u677f', copied: '\u5df2\u590d\u5236',
          pressCopy: '\u8bf7\u6309 \u2318/Ctrl+C', close: '\u5173\u95ed', enlarge: '\u653e\u5927\uff1a',
          screenshot: '\u622a\u56fe', play: '\u64ad\u653e\u6b64\u89c6\u9891' },
  };
  var T = WORDS[(document.documentElement.lang || 'en').slice(0, 2).toLowerCase()] || WORDS.en;

  /* --- theme ------------------------------------------------------------ */

  var STORE = 'snmplens-theme';
  var MODES = ['auto', 'light', 'dark'];

  var ICON = {
    // A monitor: "whatever this machine says".
    auto: '<path d="M1.75 2h12.5A1.75 1.75 0 0 1 16 3.75v7.5A1.75 1.75 0 0 1 14.25 13H9.5v1h2.25a.75.75 0 0 1 0 1.5h-6a.75.75 0 0 1 0-1.5H8v-1H3.25A1.75 1.75 0 0 1 1.5 11.25v-7.5A1.75 1.75 0 0 1 3.25 2Zm0 1.5a.25.25 0 0 0-.25.25v7.5c0 .138.112.25.25.25h11a.25.25 0 0 0 .25-.25v-7.5a.25.25 0 0 0-.25-.25Z"/>',
    light: '<path d="M8 11a3 3 0 1 1 0-6 3 3 0 0 1 0 6Zm0-1.5a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3ZM8 0a.75.75 0 0 1 .75.75v1a.75.75 0 0 1-1.5 0v-1A.75.75 0 0 1 8 0Zm0 13a.75.75 0 0 1 .75.75v1a.75.75 0 0 1-1.5 0v-1A.75.75 0 0 1 8 13ZM0 8a.75.75 0 0 1 .75-.75h1a.75.75 0 0 1 0 1.5h-1A.75.75 0 0 1 0 8Zm13 0a.75.75 0 0 1 .75-.75h1a.75.75 0 0 1 0 1.5h-1A.75.75 0 0 1 13 8ZM2.34 2.34a.75.75 0 0 1 1.06 0l.7.7a.75.75 0 0 1-1.06 1.07l-.7-.71a.75.75 0 0 1 0-1.06Zm9.56 9.56a.75.75 0 0 1 1.06 0l.7.7a.75.75 0 1 1-1.06 1.06l-.7-.7a.75.75 0 0 1 0-1.06Zm1.76-9.56a.75.75 0 0 1 0 1.06l-.7.71a.75.75 0 1 1-1.06-1.07l.7-.7a.75.75 0 0 1 1.06 0ZM4.1 11.9a.75.75 0 0 1 0 1.06l-.7.7a.75.75 0 0 1-1.06-1.06l.7-.7a.75.75 0 0 1 1.06 0Z"/>',
    dark: '<path d="M9.598 1.591a.749.749 0 0 1 .785-.175 7.001 7.001 0 1 1-8.967 8.967.75.75 0 0 1 .961-.96 5.5 5.5 0 0 0 7.046-7.046.75.75 0 0 1 .175-.786Zm1.616 1.945a7 7 0 0 1-7.678 7.678 5.499 5.499 0 1 0 7.678-7.678Z"/>',
  };

  var LABEL = { auto: T.auto, light: T.light, dark: T.dark };

  function stored() {
    try {
      var v = localStorage.getItem(STORE);
      return MODES.indexOf(v) >= 0 ? v : 'auto';
    } catch (e) {
      // A private window can throw on read. Following the system is the right
      // answer there anyway.
      return 'auto';
    }
  }

  function apply(mode) {
    if (mode === 'auto') document.documentElement.removeAttribute('data-theme');
    else document.documentElement.setAttribute('data-theme', mode);
  }

  function buildToggle() {
    var host = document.querySelector('[data-theme-toggle]');
    if (!host) return;

    var current = stored();
    host.className = 'theme-toggle';
    host.setAttribute('role', 'group');
    host.setAttribute('aria-label', T.theme);
    host.hidden = false;
    host.innerHTML = '';

    var buttons = MODES.map(function (mode) {
      var b = document.createElement('button');
      b.type = 'button';
      b.title = LABEL[mode];
      b.setAttribute('aria-label', LABEL[mode]);
      b.setAttribute('aria-pressed', String(mode === current));
      b.innerHTML = '<svg viewBox="0 0 16 16" aria-hidden="true">' + ICON[mode] + '</svg>';
      b.addEventListener('click', function () {
        current = mode;
        apply(mode);
        try {
          if (mode === 'auto') localStorage.removeItem(STORE);
          else localStorage.setItem(STORE, mode);
        } catch (e) { /* the choice still holds for this page */ }
        buttons.forEach(function (other, i) {
          other.setAttribute('aria-pressed', String(MODES[i] === mode));
        });
      });
      host.appendChild(b);
      return b;
    });
  }

  /* --- copy buttons ----------------------------------------------------- */

  // Every <pre> on this site is a command someone is meant to run, and the
  // longest of them is a build invocation nobody should be retyping.
  function addCopyButtons() {
    if (!navigator.clipboard) return;

    document.querySelectorAll('pre').forEach(function (pre) {
      if (pre.closest('.no-copy')) return;

      var wrap = document.createElement('div');
      wrap.className = 'copy-wrap';
      pre.parentNode.insertBefore(wrap, pre);
      wrap.appendChild(pre);

      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'copy-btn';
      btn.textContent = T.copy;
      btn.setAttribute('aria-label', T.copyLabel);

      btn.addEventListener('click', function () {
        navigator.clipboard.writeText(pre.innerText.replace(/\n+$/, '')).then(function () {
          btn.textContent = T.copied;
          btn.classList.add('is-done');
          setTimeout(function () {
            btn.textContent = T.copy;
            btn.classList.remove('is-done');
          }, 1600);
        }, function () {
          btn.textContent = T.pressCopy;
        });
      });

      wrap.appendChild(btn);
    });
  }

  /* --- zoom ------------------------------------------------------------- */

  /**
   * Click a screenshot or a clip to see it at full size.
   *
   * These are pictures of an interface: the detail IS the content, and at the
   * width of a two-column grid a reader can see that there is a table but not
   * what is in it. The enlarged copy is the SAME element cloned, so it keeps its
   * srcset — the browser then picks the 2000 px rung it declined at card size —
   * and a clip keeps playing rather than restarting from its poster.
   *
   * A native <dialog>, so Escape and the focus trap are the browser's job rather
   * than ours.
   */
  function addZoom() {
    var figures = document.querySelectorAll('figure.shot, figure.clip');
    if (!figures.length || !window.HTMLDialogElement) return;

    var dialog = document.createElement('dialog');
    dialog.className = 'zoom';
    dialog.innerHTML = '<button class="zoom-close" type="button" aria-label="' + T.close + '">&times;</button>'
      + '<div class="zoom-body"></div>';
    document.body.appendChild(dialog);
    var body = dialog.querySelector('.zoom-body');

    function close() {
      dialog.close();
      body.innerHTML = '';
    }

    dialog.querySelector('.zoom-close').addEventListener('click', close);

    // Emptied on `close` so a paused video stops downloading — but only if the
    // dialog is still shut. The close EVENT is queued as a task rather than
    // fired synchronously, so closing one figure and opening the next in the
    // same gesture ran this handler AFTER the new content was in place, and
    // showed an empty box.
    dialog.addEventListener('close', function () {
      if (!dialog.open) body.innerHTML = '';
    });
    // A click on the backdrop lands on the dialog itself, never on its content.
    dialog.addEventListener('click', function (e) { if (e.target === dialog) close(); });

    figures.forEach(function (fig) {
      // The whole figure is the target, but only the media is cloned: a caption
      // repeated under a full-bleed image is the one part that does not need to
      // be bigger.
      var media = fig.querySelector('img, video');
      if (!media) return;

      /* A real button INSIDE the figure, not a role on the figure itself.
       *
       * role="button" overrode the native figure role, and a figcaption is the
       * caption of a figure — so "A walk of ifTable, pivoted into columns and
       * split by INDEX" stopped being the caption of anything, while the
       * aria-label meant it was not part of the accessible name either. The
       * text was in the DOM and related to nothing.
       *
       * It was also nested-interactive: playVisibleClips appends a real
       * <button class="clip-play"> into this same element, so a reader with
       * reduced motion — or any browser that declined autoplay — got a button
       * inside a button. */
      var label = T.enlarge + (media.alt || media.getAttribute('aria-label') || T.screenshot);
      var zoomBtn = document.createElement('button');
      zoomBtn.type = 'button';
      zoomBtn.className = 'zoom-open';
      zoomBtn.setAttribute('aria-label', label);

      function open() {
        var copy = media.cloneNode(true);
        copy.removeAttribute('class');
        copy.removeAttribute('loading');
        if (copy.tagName === 'VIDEO') {
          copy.autoplay = true;
          copy.loop = true;
          copy.muted = true;
          copy.controls = true;
        }
        body.innerHTML = '';
        body.appendChild(copy);

        var cap = fig.querySelector('figcaption');
        if (cap) {
          var p = document.createElement('p');
          p.className = 'zoom-caption';
          p.innerHTML = cap.innerHTML;
          body.appendChild(p);
        }
        dialog.showModal();
      }

      zoomBtn.addEventListener('click', open);
      fig.appendChild(zoomBtn);
    });
  }

  /* --- clips ------------------------------------------------------------ */

  /**
   * Play a clip while it is on screen, and only then.
   *
   * The markup used to carry `autoplay`, and measuring what a browser actually
   * fetched showed why that was wrong: all EIGHT clips were downloaded on load —
   * including the four the theme hides, since `display: none` does not stop an
   * autoplaying video from loading. Half the bytes were for pictures nobody
   * would ever see, and four videos looped for ever whether or not the reader
   * had scrolled anywhere near them.
   *
   * A hidden element never intersects, so the wrong-theme clips are now never
   * requested at all.
   *
   * Reduced motion is honoured by not starting them and giving them controls
   * instead: the poster is the last frame, so a reader who does not want motion
   * still sees the result, and can play it if they choose.
   */
  function playVisibleClips() {
    var clips = document.querySelectorAll('.clip video');
    if (!clips.length) return;

    var still = window.matchMedia
      && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    /**
     * When a clip will not play by itself, offer it rather than force it.
     *
     * NOT `video.controls = true`, which is what this did first: a row of
     * native player chromes changes the look of the whole section, and a reader
     * who asked for less motion did not ask for a different page. The poster is
     * the LAST frame — the result — so the still is already informative, and
     * this adds one small button over it.
     */
    function offer(v) {
      var fig = v.closest('figure');
      if (!fig || fig.querySelector('.clip-play')) return;

      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'clip-play';
      btn.setAttribute('aria-label', T.play);
      btn.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true">'
        + '<path d="M8 5.5a1 1 0 0 1 1.53-.85l9 6.5a1 1 0 0 1 0 1.7l-9 6.5A1 1 0 0 1 8 18.5Z"/></svg>';

      btn.addEventListener('click', function () {
        // No stopPropagation any more: the zoom lives on its own <button>
        // overlay rather than on the figure, so this click has nothing to
        // bubble into. Keeping it would describe a structure that no longer
        // exists.
        btn.remove();
        v.controls = true;
        v.play().catch(function () { /* nothing more to offer */ });
      });

      fig.appendChild(btn);
    }

    /* Attach the poster at the moment the clip is about to be seen.
     *
     * A poster has no lazy equivalent: the browser fetches it as soon as the
     * attribute exists, whatever the element's visibility. Measured on the
     * live page, all eight were requested at t≈180 ms — 368 KB, of which
     * 194 KB was for the four figures the theme HIDES and nobody can see,
     * fetched 701 ms before the LCP image and at a higher priority. site.css
     * hides the <figure>, and the mechanism that correctly saves the
     * wrong-theme stills does not reach inside it.
     *
     * So the file name waits in data-poster until this runs. A reader with no
     * JavaScript gets correctly-sized empty boxes with their figcaptions
     * instead of eight posters, which is the accepted cost.
     */
    function showPoster(v) {
      if (!v.dataset.poster) return;
      v.poster = v.dataset.poster;
      delete v.dataset.poster;
    }

    if (!window.IntersectionObserver) {
      /* No observer to hang it on, so the height is the gate. `forEach(offer)`
       * with no gate is exactly how the saving is lost: it puts all eight
       * posters back, including the four the theme hides. */
      clips.forEach(function (v) {
        if (v.getBoundingClientRect().height > 0) {
          showPoster(v);
          offer(v);
        }
      });
      return;
    }

    var seen = new IntersectionObserver(function (entries) {
      entries.forEach(function (e) {
        if (e.isIntersecting) {
          showPoster(e.target);
          /* A reader who asked for less motion still gets the observer, rather
           * than the immediate `forEach(offer)` this used to take — that is
           * what keeps the four hidden posters unfetched for them too. */
          if (still) {
            offer(e.target);
            return;
          }
          // play() rejects when the browser declines — a stricter autoplay
          // policy, a saver mode, a background tab. Not an error worth
          // surfacing: the poster is already the informative frame, so offer
          // the clip instead of reporting a failure nobody can act on.
          var p = e.target.play();
          if (p && p.catch) p.catch(function () { offer(e.target); });
        } else if (!still) {
          e.target.pause();
        }
      });
    }, { rootMargin: '150px 0px', threshold: 0.15 });

    clips.forEach(function (v) { seen.observe(v); });
  }

  /* --- documentation menu ---------------------------------------------- */

  /**
   * Mark, in the documentation menu, the section of the page on screen.
   *
   * The menu lists the page's own sections under its link (tools/doctoc.mjs
   * writes it). Progressive: without this every link still works, the menu just
   * does not follow you. It was an IntersectionObserver copied inline into each
   * page, asking which section crossed a band near the top of the window. The
   * guides are written as headings, not sections, and a heading crosses such a
   * band for a moment and leaves it, so between two headings nothing would be
   * marked. The question now works for both: the last heading or section whose
   * top has passed a line 30% down the window.
   */
  function followSections() {
    var toc = document.querySelector('.toc');
    if (!toc) return;

    openWideMenu(toc);

    var marks = [];
    toc.querySelectorAll('a.sub').forEach(function (a) {
      var el = document.getElementById(decodeURIComponent(a.hash.slice(1)));
      if (el) marks.push({ el: el, link: a });
    });

    /* The column is taller than the window on most pages and scrolls on its
     * own, and the guides are at the bottom of it: their sections began out of
     * sight. So the page being read is brought into the column's view, from
     * its group's heading to its last section, and the marked section kept
     * there. Only the column's scrollTop moves; scrollIntoView would scroll the
     * page with it. On a phone the menu does not scroll and this does nothing. */
    function offset(el) {
      return el.getBoundingClientRect().top - toc.getBoundingClientRect().top + toc.scrollTop;
    }
    function show(from, to) {
      if (toc.scrollHeight <= toc.clientHeight) return;
      var top = offset(from);
      var bottom = offset(to) + to.offsetHeight;
      if (top < toc.scrollTop) toc.scrollTop = top;
      else if (bottom > toc.scrollTop + toc.clientHeight) toc.scrollTop = Math.min(top, bottom - toc.clientHeight);
    }

    var page = toc.querySelector('a[aria-current="page"]');
    if (page) {
      var head = page;
      while (head.previousElementSibling && head.tagName !== 'STRONG') head = head.previousElementSibling;
      show(head.tagName === 'STRONG' ? head : page, marks.length ? marks[marks.length - 1].link : page);
    }

    if (!marks.length) return;

    var current = null;
    var queued = false;

    function update() {
      queued = false;
      // Never above 200 px: a link brings a section 11rem down the window (the
      // page's scroll-padding and the section's scroll-margin together), which
      // on a short window is below 30% of it, and the section followed would
      // not be the one marked.
      var line = Math.max(window.innerHeight * 0.3, 200);
      var next = null;
      for (var i = 0; i < marks.length; i++) {
        if (marks[i].el.getBoundingClientRect().top <= line) next = marks[i];
        else break;
      }
      // The last sections of a page can be too short to ever reach the line;
      // at the bottom of the page, the last one that is on screen is current.
      var doc = document.documentElement;
      if (window.innerHeight + window.pageYOffset >= doc.scrollHeight - 2) {
        for (var j = marks.length - 1; j >= 0; j--) {
          if (marks[j].el.getBoundingClientRect().top < window.innerHeight) { next = marks[j]; break; }
        }
      }
      if (next === current) return;
      if (current) {
        current.link.classList.remove('current');
        current.link.removeAttribute('aria-current');
      }
      current = next;
      if (current) {
        current.link.classList.add('current');
        current.link.setAttribute('aria-current', 'true');
        show(current.link, current.link);
      }
    }

    function queue() {
      if (queued) return;
      queued = true;
      window.requestAnimationFrame(update);
    }

    window.addEventListener('scroll', queue, { passive: true });
    window.addEventListener('resize', queue);
    update();
  }

  /* A browser without ::details-content cannot show a closed <details>, so the
   * stylesheet keeps the summary there (see .toc summary in site.css) and the
   * column would start folded on a wide screen. Open it while the window is
   * wide; without JavaScript as well, it is one click away. */
  function openWideMenu(toc) {
    var details = toc.querySelector('details');
    if (!details || !window.matchMedia) return;
    if (window.CSS && CSS.supports && CSS.supports('selector(::details-content)')) return;
    var wide = window.matchMedia('(min-width: 901px)');
    function fit() { details.open = wide.matches; }
    fit();
    if (wide.addEventListener) wide.addEventListener('change', fit);
    else if (wide.addListener) wide.addListener(fit);
  }

  /* The home page's download button names the visitor's platform. The markup
   * holds one button per platform and a generic one, which is what shows
   * without scripts or when the platform cannot be told; github.js then points
   * each at its asset in the latest release. */
  function pickPlatform() {
    var hosts = document.querySelectorAll('[data-pick]');
    if (!hosts.length) return;
    var ua = (navigator.userAgent || '') + ' ' + (navigator.platform || '');
    var plat = null;
    if (/Android|iPhone|iPad/i.test(ua)) plat = null; // nothing to install there
    else if (/Win/i.test(ua)) plat = 'windows';
    else if (/Mac/i.test(ua)) plat = 'macos';
    else if (/Linux|X11/i.test(ua)) plat = 'linux';
    if (!plat) return;
    Array.prototype.forEach.call(hosts, function (h) { h.setAttribute('data-picked', plat); });
  }

  /* The home page's tour: one panel at a time once a tab strip can choose it.
   * Without scripts every panel is shown, one after the other. Arrow keys,
   * Home and End move between the tabs, as the ARIA pattern has them. */
  function buildTabs() {
    Array.prototype.forEach.call(document.querySelectorAll('[data-tabs]'), function (box) {
      var tabs = Array.prototype.slice.call(box.querySelectorAll('[role="tab"]'));
      if (!tabs.length) return;
      function select(tab, focus) {
        tabs.forEach(function (t) {
          var on = t === tab;
          t.setAttribute('aria-selected', on ? 'true' : 'false');
          t.tabIndex = on ? 0 : -1;
          var panel = document.getElementById(t.getAttribute('aria-controls'));
          if (panel) panel.hidden = !on;
        });
        if (focus) tab.focus();
      }
      tabs.forEach(function (t, i) {
        t.addEventListener('click', function () { select(t, false); });
        t.addEventListener('keydown', function (e) {
          var next = null;
          if (e.key === 'ArrowRight') next = tabs[(i + 1) % tabs.length];
          else if (e.key === 'ArrowLeft') next = tabs[(i - 1 + tabs.length) % tabs.length];
          else if (e.key === 'Home') next = tabs[0];
          else if (e.key === 'End') next = tabs[tabs.length - 1];
          if (next) { e.preventDefault(); select(next, true); }
        });
      });
      box.classList.add('is-tabbed');
      select(tabs[0], false);
    });
  }

  buildToggle();
  addCopyButtons();
  addZoom();
  playVisibleClips();
  followSections();
  pickPlatform();
  buildTabs();
})();
