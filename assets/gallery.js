
(function () {
  var G = window.GALLERY || { photos: [], allowDownload: false };
  var photos = G.photos || [];
  var grid = document.getElementById('g-grid');
  if (!grid) return;

  var TARGET_ROW_H = window.innerWidth < 640 ? 150 : 230;
  var GAP = 4;
  var WD = ['日','月','火','水','木','金','土'];

  // 撮影時刻文字列(例 "2026-11-09T21:40:04.000+00:00")を、閲覧者の
  // タイムゾーンに変換せず「撮影地のウォールクロック」として扱うため、
  // 文字列から直接各パートを取り出す。
  function parseTime(s) {
    if (!s || s.length < 16) return null;
    var y = +s.slice(0, 4), mo = +s.slice(5, 7), d = +s.slice(8, 10);
    var hh = s.slice(11, 13), mm = s.slice(14, 16);
    return { y: y, mo: mo, d: d, hh: hh, mm: mm, key: s.slice(0, 10) };
  }
  function dateLabel(t) {
    if (!t) return '日付不明';
    var wd = WD[new Date(t.y, t.mo - 1, t.d).getDay()];
    return t.y + '年' + t.mo + '月' + t.d + '日 (' + wd + ')';
  }
  function timeLabel(t) { return t ? t.hh + ':' + t.mm : ''; }

  // 撮影時刻の降順(新しい→古い)に並べ、通し番号を振る
  photos.sort(function (a, b) {
    var ta = a.time || '', tb = b.time || '';
    return ta < tb ? 1 : ta > tb ? -1 : 0;
  });
  photos.forEach(function (p, idx) { p._i = idx; });

  function groupByDate() {
    var groups = [], cur = null;
    photos.forEach(function (p) {
      var t = parseTime(p.time);
      var key = t ? t.key : '?';
      if (!cur || cur.key !== key) {
        cur = { key: key, t: t, items: [] };
        groups.push(cur);
      }
      cur.items.push(p);
    });
    return groups;
  }

  // 1 セクション分の justified レイアウトを container に描画
  function layoutInto(container, items, containerW) {
    var row = [], rowRatio = 0;
    function flush(stretch) {
      if (!row.length) return;
      var rowEl = document.createElement('div');
      rowEl.className = 'g-row';
      rowEl.style.marginBottom = GAP + 'px';
      var available = containerW - GAP * (row.length - 1);
      var h = stretch ? Math.min(available / rowRatio, TARGET_ROW_H * 1.6)
                      : TARGET_ROW_H;
      row.forEach(function (p, i) {
        var w = (p.w / p.h) * h;
        var tile = document.createElement('a');
        tile.className = 'g-tile' + (p.video ? ' is-video' : '');
        tile.href = p.view;
        tile.style.width = w + 'px';
        tile.style.height = h + 'px';
        tile.style.flex = '1 1 ' + w + 'px';
        if (i < row.length - 1) tile.style.marginRight = GAP + 'px';
        var img = document.createElement('img');
        img.loading = 'lazy';
        img.src = p.thumb;
        img.alt = p.name || '';
        img.addEventListener('load', function () { img.classList.add('loaded'); });
        if (img.complete) img.classList.add('loaded');
        tile.appendChild(img);
        tile.addEventListener('click', function (e) {
          e.preventDefault();
          openLightbox(p._i);
        });
        rowEl.appendChild(tile);
      });
      container.appendChild(rowEl);
      row = []; rowRatio = 0;
    }
    items.forEach(function (p) {
      row.push(p); rowRatio += p.w / p.h;
      if (rowRatio * TARGET_ROW_H + GAP * (row.length - 1) >= containerW) {
        flush(true);
      }
    });
    flush(false); // 各セクション末尾の半端な行は引き伸ばさない
  }

  function buildLayout() {
    grid.innerHTML = '';
    var containerW = grid.clientWidth - GAP * 2;
    groupByDate().forEach(function (g) {
      var sec = document.createElement('section');
      sec.className = 'g-section';
      var head = document.createElement('div');
      head.className = 'g-date';
      head.innerHTML = dateLabel(g.t) + '<small>' + g.items.length + ' 枚</small>';
      sec.appendChild(head);
      layoutInto(sec, g.items, containerW);
      grid.appendChild(sec);
    });
  }

  /* ---------- Lightbox ---------- */
  var lb, lbImg, lbVideo, lbCount, lbCap, dlBtn, cur = 0, isOpen = false;
  var scale = 1, tx = 0, ty = 0, panning = false, sx = 0, sy = 0, sTx = 0, sTy = 0;

  function buildLightbox() {
    lb = document.createElement('div');
    lb.className = 'lb';
    lb.innerHTML =
      '<div class="lb-top">' +
        '<span class="lb-count"></span>' +
        '<div class="lb-actions">' +
          (G.allowDownload ? '<a class="lb-btn lb-dl" title="ダウンロード" download>↓</a>' : '') +
          '<button class="lb-btn lb-close" title="閉じる" aria-label="閉じる">✕</button>' +
        '</div>' +
      '</div>' +
      '<button class="lb-btn lb-nav lb-prev" aria-label="前へ">‹</button>' +
      '<div class="lb-stage">' +
        '<img class="lb-img lb-media" alt="">' +
        '<video class="lb-video lb-media" controls playsinline preload="metadata" style="display:none"></video>' +
      '</div>' +
      '<button class="lb-btn lb-nav lb-next" aria-label="次へ">›</button>' +
      '<div class="lb-caption"></div>';
    document.body.appendChild(lb);
    lbImg = lb.querySelector('.lb-img');
    lbVideo = lb.querySelector('.lb-video');
    lbCount = lb.querySelector('.lb-count');
    lbCap = lb.querySelector('.lb-caption');
    dlBtn = lb.querySelector('.lb-dl');

    lb.querySelector('.lb-close').addEventListener('click', closeLightbox);
    lb.querySelector('.lb-prev').addEventListener('click', function () { show(cur - 1, -1); });
    lb.querySelector('.lb-next').addEventListener('click', function () { show(cur + 1, 1); });
    lb.querySelector('.lb-stage').addEventListener('click', function (e) {
      if (e.target === e.currentTarget) closeLightbox();
    });

    // ---- ズーム操作 ----
    // ホイール: カーソル位置を中心に拡縮
    lb.querySelector('.lb-stage').addEventListener('wheel', function (e) {
      if (lbImg.style.display === 'none') return;
      e.preventDefault();
      var dy = e.deltaMode === 1 ? e.deltaY * 33 : e.deltaY;
      zoomTo(scale * Math.exp(-dy * 0.0018), e.clientX, e.clientY, false);
    }, { passive: false });

    // ポインタ(マウス/タッチ/ペン)でドラッグ・ピンチ
    var pts = {}, pinchStart = null, moved = false, downX = 0, downY = 0, lastTap = 0;
    function ptList() { return Object.keys(pts).map(function (k) { return pts[k]; }); }
    function pinchInfo() {
      var a = ptList();
      return { d: Math.hypot(a[0].x - a[1].x, a[0].y - a[1].y),
               x: (a[0].x + a[1].x) / 2, y: (a[0].y + a[1].y) / 2 };
    }
    lbImg.addEventListener('pointerdown', function (e) {
      if (e.pointerType === 'mouse' && e.button !== 0) return;
      e.preventDefault();
      lbImg.setPointerCapture(e.pointerId);
      pts[e.pointerId] = { x: e.clientX, y: e.clientY };
      var n = ptList().length;
      if (n === 1) {
        moved = false; downX = e.clientX; downY = e.clientY;
        sx = e.clientX; sy = e.clientY; sTx = tx; sTy = ty;
        panning = scale > 1;
        if (panning) lbImg.classList.add('panning');
      } else if (n === 2) {
        panning = false; moved = true;
        var pi = pinchInfo();
        pinchStart = { d: pi.d, x: pi.x, y: pi.y, scale: scale, tx: tx, ty: ty };
      }
    });
    lbImg.addEventListener('pointermove', function (e) {
      if (!pts[e.pointerId]) return;
      pts[e.pointerId] = { x: e.clientX, y: e.clientY };
      if (Math.abs(e.clientX - downX) + Math.abs(e.clientY - downY) > 6) moved = true;
      var n = ptList().length;
      if (n >= 2 && pinchStart) {
        var pi = pinchInfo();
        // ピンチ開始時の状態から、指の中点を基準に拡縮+平行移動
        scale = pinchStart.scale; tx = pinchStart.tx; ty = pinchStart.ty;
        zoomTo(pinchStart.scale * pi.d / pinchStart.d, pinchStart.x, pinchStart.y, false, true);
        tx += pi.x - pinchStart.x; ty += pi.y - pinchStart.y;
        lbImg.classList.add('zoomed'); lbImg.classList.remove('smooth');
        clampPan(); applyTransform();
      } else if (panning) {
        tx = sTx + (e.clientX - sx); ty = sTy + (e.clientY - sy);
        clampPan(); applyTransform();
      }
    });
    function endPointer(e) {
      if (!pts[e.pointerId]) return;
      delete pts[e.pointerId];
      var n = ptList().length;
      if (n < 2) pinchStart = null;
      if (n === 1) {  // ピンチ後に残った指でそのままパン
        var a = ptList()[0];
        sx = a.x; sy = a.y; sTx = tx; sTy = ty; panning = scale > 1;
      }
      if (n === 0) {
        panning = false; lbImg.classList.remove('panning');
        if (scale < 1.02) resetZoom();
        if (e.type === 'pointerup' && !moved) handleTap(e);
      }
    }
    lbImg.addEventListener('pointerup', endPointer);
    lbImg.addEventListener('pointercancel', endPointer);

    // マウス: クリックで拡大/元に戻す。タッチ: ダブルタップで拡大/元に戻す
    function handleTap(e) {
      if (e.pointerType === 'mouse') { toggleZoom(e.clientX, e.clientY); return; }
      var now = Date.now();
      if (now - lastTap < 300) { lastTap = 0; toggleZoom(e.clientX, e.clientY); }
      else lastTap = now;
    }
    function toggleZoom(x, y) {
      if (scale > 1) resetZoom(); else zoomTo(2.5, x, y, true);
    }

    // スワイプ(ズームしていない時だけ左右切替)
    var tStartX = 0, tStartY = 0, tracking = false;
    lb.addEventListener('touchstart', function (e) {
      // 動画コントロール操作中はスワイプ無効
      if (scale !== 1 || e.touches.length !== 1 || e.target.closest('video')) {
        tracking = false; return;
      }
      tracking = true; tStartX = e.touches[0].clientX; tStartY = e.touches[0].clientY;
    }, { passive: true });
    lb.addEventListener('touchend', function (e) {
      if (!tracking) return;
      var dx = e.changedTouches[0].clientX - tStartX;
      var dy = e.changedTouches[0].clientY - tStartY;
      if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(dy)) {
        var d = dx < 0 ? 1 : -1;
        show(cur + d, d);
      } else if (dy > 90 && Math.abs(dy) > Math.abs(dx)) {
        closeLightbox(); // 下スワイプで閉じる
      }
    }, { passive: true });

    document.addEventListener('keydown', function (e) {
      if (!isOpen) return;
      if (e.key === 'Escape') closeLightbox();
      else if (e.key === 'ArrowLeft') show(cur - 1, -1);
      else if (e.key === 'ArrowRight') show(cur + 1, 1);
    });
  }

  var MAX_SCALE = 8;
  function applyTransform() {
    lbImg.style.transform = scale === 1 && tx === 0 && ty === 0 ? '' :
      'translate(' + tx + 'px,' + ty + 'px) scale(' + scale + ')';
  }
  function resetZoom() {
    scale = 1; tx = 0; ty = 0;
    lbImg.classList.remove('zoomed', 'smooth', 'panning'); applyTransform();
  }
  // 拡大時に画像が画面外へ逃げないようパン量を制限
  function clampPan() {
    var st = lbImg.parentNode;
    var mx = Math.max(0, (lbImg.offsetWidth * scale - st.clientWidth) / 2);
    var my = Math.max(0, (lbImg.offsetHeight * scale - st.clientHeight) / 2);
    tx = Math.max(-mx, Math.min(mx, tx));
    ty = Math.max(-my, Math.min(my, ty));
  }
  // (cx, cy) の画面上の点を固定したまま倍率 s にする
  function zoomTo(s, cx, cy, smooth, noApply) {
    s = Math.max(1, Math.min(MAX_SCALE, s));
    var r = lbImg.getBoundingClientRect();
    var bx = r.left + r.width / 2 - tx, by = r.top + r.height / 2 - ty; // 変形前の中心
    var k = s / scale;
    tx = cx - bx - k * (cx - bx - tx);
    ty = cy - by - k * (cy - by - ty);
    scale = s;
    if (noApply) return;
    if (scale <= 1.001) { resetZoom(); return; }
    lbImg.classList.add('zoomed');
    lbImg.classList.toggle('smooth', !!smooth);
    clampPan(); applyTransform();
  }

  function preload(i) {
    if (i < 0 || i >= photos.length) return;
    var im = new Image(); im.src = photos[i].view;
  }
  function show(i, dir) {
    if (i < 0) i = photos.length - 1;
    if (i >= photos.length) i = 0;
    cur = i; resetZoom();
    var p = photos[i];
    // 前の動画を停止
    lbVideo.pause(); lbVideo.removeAttribute('src'); lbVideo.load();
    var el;
    if (p.video) {
      lbImg.style.display = 'none';
      lbVideo.style.display = '';
      lbVideo.poster = p.thumb;
      lbVideo.src = p.view;
      el = lbVideo;
    } else {
      lbVideo.style.display = 'none';
      lbImg.style.display = '';
      lbImg.src = p.view; lbImg.alt = p.name || '';
      el = lbImg;
    }
    // 左右ナビ時はスライドインのアニメーションを再生
    if (dir) {
      el.style.setProperty('--lb-dir', (dir > 0 ? '40px' : '-40px'));
      el.classList.remove('slide-in');
      void el.offsetWidth; // reflow してアニメーションを再始動
      el.classList.add('slide-in');
    } else {
      el.classList.remove('slide-in');
    }
    lbCount.textContent = (i + 1) + ' / ' + photos.length;
    var t = parseTime(p.time);
    var cap = t ? (dateLabel(t) + ' ' + timeLabel(t)) : '';
    if (p.name) cap += (cap ? '　' : '') + p.name;
    lbCap.textContent = cap;
    if (dlBtn) { dlBtn.href = p.view; dlBtn.setAttribute('download', p.name || p.view); }
    if (!p.video) { preload(i + 1); preload(i - 1); }
  }
  function openLightbox(i) {
    if (!lb) buildLightbox();
    isOpen = true;
    lb.style.display = 'block';
    document.body.style.overflow = 'hidden';
    show(i, 0);
    // display 反映後に .show を付けてフェード+スケールインさせる
    requestAnimationFrame(function () {
      requestAnimationFrame(function () { lb.classList.add('show'); });
    });
  }
  function closeLightbox() {
    isOpen = false;
    lb.classList.remove('show');
    document.body.style.overflow = '';
    if (lbVideo) { lbVideo.pause(); }
    setTimeout(function () { if (!isOpen) lb.style.display = 'none'; }, 300);
  }

  /* ---------- init ---------- */
  buildLayout();
  var rt, lastW = window.innerWidth;
  window.addEventListener('resize', function () {
    // 幅が変わらない resize(モバイルのアドレスバー開閉など)は無視。
    // ここで再構築するとスクロール位置が先頭に戻ってしまう。
    if (window.innerWidth === lastW) return;
    lastW = window.innerWidth;
    clearTimeout(rt);
    rt = setTimeout(function () {
      TARGET_ROW_H = window.innerWidth < 640 ? 150 : 230;
      buildLayout();
    }, 150);
  });
})();
// 公開期限カウントダウン(h1 の下に大きく表示)。期限到達で写真を隠す。
(function () {
  var G = window.GALLERY || {};
  var el = document.getElementById('g-countdown');
  if (!el || !G.expiresAt) return;
  var end = Date.parse(G.expiresAt);
  if (isNaN(end)) return;
  el.innerHTML = '<span class="g-countdown-label">公開終了まで</span>' +
                 '<span class="g-countdown-num"></span>';
  var num = el.querySelector('.g-countdown-num');
  var label = el.querySelector('.g-countdown-label');
  el.hidden = false;
  function pad(n) { return (n < 10 ? '0' : '') + n; }
  var timer;
  function tick() {
    var left = Math.floor((end - Date.now()) / 1000);
    if (left <= 0) {
      clearInterval(timer);
      label.textContent = '';
      num.textContent = '公開期限が終了しました';
      el.className = 'g-countdown is-over';
      document.body.classList.add('g-expired');
      return;
    }
    var d = Math.floor(left / 86400), h = Math.floor(left % 86400 / 3600),
        m = Math.floor(left % 3600 / 60), sec = left % 60;
    num.textContent = (d > 0 ? d + '日 ' : '') + pad(h) + ':' + pad(m) + ':' + pad(sec);
    el.className = 'g-countdown' + (left <= 60 ? ' is-urgent' : left <= 600 ? ' is-soon' : '');
  }
  tick();
  timer = setInterval(tick, 1000);
  // スリープ復帰やタブ復帰時にすぐ追従
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) tick();
  });
})();
