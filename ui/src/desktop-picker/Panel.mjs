import React from "react";
import { createModel } from "./model.mjs";
import { matchRows } from "./match.mjs";

const h = React.createElement;

const DEFAULT_WORDS = Object.freeze({
  title: "资料集",
  list: "资料集列表",
  hint: "选择一项，确认后打开。",
  refresh: "刷新",
  loading: "读取中…",
  live: "使用中",
  locked: "不可用",
  readError: "暂时无法读取，请刷新重试。",
  openError: "打开失败，原来的资料集仍在使用。",
  retry: "请稍后重试",
  empty: "还没有资料集",
  chosen: "已选择",
  inUse: "当前使用",
  none: "未打开",
  waiting: "正在打开…",
  open: "打开所选",
  search: "搜索名称或编号",
  clear: "清空搜索",
  noResults: "没有匹配的资料集",
  retryAction: "重试",
  willOpen: "将打开",
  opening: "正在打开",
  opened: "已打开",
  hiddenChoice: "不在当前筛选中",
  currentHidden: "当前不在筛选中"
});

const svgBase = {
  viewBox: "0 0 16 16",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.7,
  strokeLinecap: "round",
  strokeLinejoin: "round",
  "aria-hidden": true,
  focusable: "false"
};

const SearchIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-search" },
  h("circle", { cx: 7, cy: 7, r: 4.5 }),
  h("path", { d: "M10.4 10.4L13.6 13.6" }));

const ClearIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-clear" },
  h("path", { d: "M4.5 4.5L11.5 11.5M11.5 4.5L4.5 11.5" }));

const RefreshIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-refresh" },
  h("path", { d: "M13.2 8A5.2 5.2 0 1 1 11.7 4.3" }),
  h("path", { d: "M11.8 2.2V4.7H9.3" }));

const CheckIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-check", strokeWidth: 2.2 },
  h("path", { d: "M3.6 8.3L6.6 11.3L12.6 4.9" }));

const LiveDotIcon = h("svg", { viewBox: "0 0 8 8", className: "ls-ico ls-ico-dot", "aria-hidden": true, focusable: "false" },
  h("circle", { cx: 4, cy: 4, r: 3, fill: "currentColor" }));

const LockIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-lock", strokeWidth: 1.6 },
  h("circle", { cx: 8, cy: 8, r: 5.5 }),
  h("path", { d: "M4.4 11.6L11.6 4.4" }));

const AlertIcon = h("svg", { ...svgBase, className: "ls-ico ls-ico-alert", strokeWidth: 1.75 },
  h("circle", { cx: 8, cy: 8, r: 6 }),
  h("path", { d: "M8 5.1V8.4M8 10.9H8.01" }));

function renderHighlight(text, needle) {
  if (!needle || !text) return text;
  const lower = text.toLowerCase();
  if (lower.length !== text.length) return text;
  let pos = 0;
  let idx = lower.indexOf(needle, pos);
  if (idx === -1) return text;
  const parts = [];
  let partKey = 0;
  while (idx !== -1) {
    if (idx > pos) parts.push(text.slice(pos, idx));
    parts.push(h("mark", { key: partKey++, className: "ls-hl" }, text.slice(idx, idx + needle.length)));
    pos = idx + needle.length;
    idx = lower.indexOf(needle, pos);
  }
  if (pos < text.length) parts.push(text.slice(pos));
  return parts;
}

const RowItem = React.memo(function RowItem({
  row, live, selected, opening, busy, needle, tabIndex, words, onSelect, onFocusRow, onKeyDownRow
}) {
  const codeText = row.code == null ? "" : String(row.code);
  const stateParts = [];
  if (row.disabled) {
    stateParts.push(words.locked);
  } else {
    if (live) stateParts.push(words.live);
    if (opening) stateParts.push(words.waiting);
    else if (selected && !live) stateParts.push(words.chosen);
  }
  const ariaLabel = [codeText, row.label, row.detail, ...stateParts].filter(Boolean).join(" · ");

  let statusNode;
  if (row.disabled) {
    statusNode = h("span", { className: "ls-tag ls-tag-locked" },
      LockIcon,
      h("span", null, words.locked));
  } else if (live) {
    statusNode = h("span", { className: "ls-tag ls-tag-live" },
      LiveDotIcon,
      h("span", null, words.live));
  } else if (opening) {
    statusNode = h("span", { className: "ls-row-status" },
      h("span", { className: "ls-tag ls-tag-opening" }, words.waiting),
      h("span", { className: "ls-radio", "aria-hidden": true }, CheckIcon));
  } else if (selected) {
    statusNode = h("span", { className: "ls-row-status" },
      h("span", { className: "ls-tag ls-tag-chosen" }, words.willOpen),
      h("span", { className: "ls-radio", "aria-hidden": true }, CheckIcon));
  } else {
    statusNode = h("span", { className: "ls-radio", "aria-hidden": true });
  }

  return h("button", {
    type: "button",
    className: "ls-row" + (opening ? " ls-row-opening" : "") + (row.disabled ? " ls-row-locked" : ""),
    "data-key": row.id,
    "aria-label": ariaLabel,
    "aria-pressed": selected,
    "aria-current": live ? "true" : undefined,
    tabIndex,
    disabled: row.disabled || busy,
    onClick: () => onSelect(row.id),
    onFocus: () => onFocusRow(row.id),
    onKeyDown: (e) => onKeyDownRow(e, row.id)
  },
  h("span", { className: "ls-mark" },
    h("span", { className: "ls-mark-text" }, renderHighlight(codeText, needle))),
  h("span", { className: "ls-info" },
    h("strong", { title: row.label }, renderHighlight(row.label, needle)),
    row.detail ? h("small", { title: row.detail }, row.detail) : null),
  statusNode);
});

function createUiState(model) {
  return { model, query: "", openingId: null, confirmedId: null, focusId: null };
}

// Keep this boundary. Text is supplied by the host via words.
export function Panel({ source, words, onClose, closeLabel, closeIcon }) {
  const w = React.useMemo(() => ({ ...DEFAULT_WORDS, ...(words || {}) }), [words]);
  const m = React.useMemo(() => createModel(source), [source]);
  const s = React.useSyncExternalStore(m.subscribe, m.get, m.get);

  const [ui, setUi] = React.useState(() => createUiState(m));
  const activeUi = ui.model === m ? ui : createUiState(m);

  const modelRef = React.useRef(m);
  modelRef.current = m;
  const openSeqRef = React.useRef(0);
  const listRef = React.useRef(null);
  const searchRef = React.useRef(null);
  const refreshRef = React.useRef(null);
  const openBtnRef = React.useRef(null);
  const retryBtnRef = React.useRef(null);
  const pendingFocusRef = React.useRef(null);
  const prevStateRef = React.useRef({ model: m, query: "" });

  const patchUi = React.useCallback((patch) => {
    setUi(prev => {
      const base = prev.model === m ? prev : createUiState(m);
      return typeof patch === "function" ? { ...base, ...patch(base) } : { ...base, ...patch };
    });
  }, [m]);

  React.useEffect(() => {
    pendingFocusRef.current = null;
    m.refresh();
    return () => { m.detach(); };
  }, [m]);

  React.useEffect(() => {
    if ((!s.loading && !s.busy) || typeof document === "undefined") return;
    const cancelPending = () => { pendingFocusRef.current = null; };
    document.addEventListener("pointerdown", cancelPending, true);
    document.addEventListener("focusin", cancelPending, true);
    return () => {
      document.removeEventListener("pointerdown", cancelPending, true);
      document.removeEventListener("focusin", cancelPending, true);
    };
  }, [s.loading, s.busy]);

  const trimmedQuery = activeUi.query.trim();
  const needle = trimmedQuery.toLowerCase();
  const isFiltering = trimmedQuery.length > 0;

  const visibleRows = React.useMemo(
    () => matchRows(s.rows, activeUi.query),
    [s.rows, activeUi.query]
  );

  const duplicateLabels = React.useMemo(() => {
    const counts = new Map();
    for (const row of s.rows) {
      counts.set(row.label, (counts.get(row.label) || 0) + 1);
    }
    const dups = new Set();
    for (const [label, count] of counts) {
      if (count > 1) dups.add(label);
    }
    return dups;
  }, [s.rows]);

  const enabledVisible = React.useMemo(
    () => visibleRows.filter(r => !r.disabled),
    [visibleRows]
  );

  const chosen = s.choice ? (s.rows.find(r => r.id === s.choice) || null) : null;
  const current = s.current ? (s.rows.find(r => r.id === s.current) || null) : null;
  const chosenVisible = Boolean(chosen && visibleRows.some(r => r.id === chosen.id));
  const currentVisible = Boolean(current && visibleRows.some(r => r.id === current.id));
  const hasPendingChoice = Boolean(chosen && s.choice !== s.current);
  const canOpen = Boolean(hasPendingChoice && chosenVisible && !s.busy && !s.loading && s.problem !== "read");

  const openingRow = s.busy && activeUi.openingId
    ? (s.rows.find(r => r.id === activeUi.openingId) || chosen)
    : null;
  const confirmedRow = !s.busy && !s.problem && activeUi.confirmedId && activeUi.confirmedId === s.current
    ? current
    : null;

  const rovingId = React.useMemo(() => {
    if (!enabledVisible.length) return null;
    if (activeUi.focusId && enabledVisible.some(r => r.id === activeUi.focusId)) return activeUi.focusId;
    if (s.choice && enabledVisible.some(r => r.id === s.choice)) return s.choice;
    if (s.current && enabledVisible.some(r => r.id === s.current)) return s.current;
    return enabledVisible[0].id;
  }, [enabledVisible, activeUi.focusId, s.choice, s.current]);

  // Capture focus & scroll position right before commit so refresh/reorder never jumps or loses focus.
  const preActive = typeof document !== "undefined" ? document.activeElement : null;
  const preFocusedRowKey = preActive && listRef.current && listRef.current.contains(preActive)
    ? preActive.getAttribute("data-key")
    : null;
  const preScrollTop = listRef.current && prevStateRef.current.model === m
    ? listRef.current.scrollTop
    : 0;

  React.useLayoutEffect(() => {
    const prev = prevStateRef.current;
    const listEl = listRef.current;
    if (listEl) {
      if (prev.model !== m) {
        listEl.scrollTop = 0;
      } else if (prev.query === activeUi.query) {
        const maxTop = Math.max(0, listEl.scrollHeight - listEl.clientHeight);
        const targetTop = Math.min(preScrollTop, maxTop);
        if (Math.abs(listEl.scrollTop - targetTop) > 1) {
          listEl.scrollTop = targetTop;
        }
      }
    }
    prevStateRef.current = { model: m, query: activeUi.query };

    if (typeof document === "undefined") return;
    const nowActive = document.activeElement;
    const lostFocus = !nowActive || nowActive === document.body || nowActive === document.documentElement;

    if (preFocusedRowKey && lostFocus && listEl) {
      const sameRow = Array.from(listEl.querySelectorAll("[data-key]"))
        .find(el => el.getAttribute("data-key") === preFocusedRowKey && !el.disabled);
      if (sameRow) {
        sameRow.focus({ preventScroll: true });
        return;
      }
    }

    if (pendingFocusRef.current === "refresh" && !s.loading && !s.busy) {
      pendingFocusRef.current = null;
      if (lostFocus) {
        if (s.problem === "read" && retryBtnRef.current && !retryBtnRef.current.disabled) {
          retryBtnRef.current.focus({ preventScroll: true });
        } else if (refreshRef.current && !refreshRef.current.disabled) {
          refreshRef.current.focus({ preventScroll: true });
        } else if (searchRef.current) {
          searchRef.current.focus({ preventScroll: true });
        }
        return;
      }
    }

    if (pendingFocusRef.current === "open" && !s.busy) {
      pendingFocusRef.current = null;
      if (lostFocus) {
        if (s.problem === "open" && retryBtnRef.current && !retryBtnRef.current.disabled) {
          retryBtnRef.current.focus({ preventScroll: true });
        } else if (s.current && listEl) {
          const curRow = Array.from(listEl.querySelectorAll("[data-key]"))
            .find(el => el.getAttribute("data-key") === s.current && !el.disabled);
          if (curRow) curRow.focus({ preventScroll: true });
          else if (searchRef.current) searchRef.current.focus({ preventScroll: true });
        } else if (searchRef.current) {
          searchRef.current.focus({ preventScroll: true });
        }
      }
    }
  });

  const focusRowById = React.useCallback((id) => {
    const listEl = listRef.current;
    if (!listEl || !id) return;
    const target = Array.from(listEl.querySelectorAll("[data-key]"))
      .find(el => el.getAttribute("data-key") === id && !el.disabled);
    if (target) {
      target.focus();
      if (typeof target.scrollIntoView === "function") {
        target.scrollIntoView({ block: "nearest" });
      }
    }
  }, []);

  const handleSelect = React.useCallback((id) => {
    if (m.select(id)) {
      patchUi({ confirmedId: null, focusId: id });
    }
  }, [m, patchUi]);

  const handleFocusRow = React.useCallback((id) => {
    patchUi(prev => (prev.focusId === id ? prev : { focusId: id }));
  }, [patchUi]);

  const handleRowKeyDown = React.useCallback((e, id) => {
    if (!enabledVisible.length) return;
    const idx = enabledVisible.findIndex(r => r.id === id);
    if (idx === -1) return;
    let nextIdx = -1;
    if (e.key === "ArrowDown") nextIdx = Math.min(enabledVisible.length - 1, idx + 1);
    else if (e.key === "ArrowUp") nextIdx = Math.max(0, idx - 1);
    else if (e.key === "Home") nextIdx = 0;
    else if (e.key === "End") nextIdx = enabledVisible.length - 1;
    else return;
    e.preventDefault();
    const nextRow = enabledVisible[nextIdx];
    if (nextRow && nextRow.id !== id) {
      patchUi({ focusId: nextRow.id });
      focusRowById(nextRow.id);
    }
  }, [enabledVisible, patchUi, focusRowById]);

  const handleSearchChange = React.useCallback((e) => {
    patchUi({ query: e.target.value });
  }, [patchUi]);

  const handleClearSearch = React.useCallback(() => {
    patchUi({ query: "" });
    if (searchRef.current) {
      searchRef.current.focus({ preventScroll: true });
    }
  }, [patchUi]);

  const handleSearchKeyDown = React.useCallback((e) => {
    if (e.key === "Escape" && activeUi.query) {
      e.preventDefault();
      patchUi({ query: "" });
    } else if (e.key === "ArrowDown" && enabledVisible.length) {
      e.preventDefault();
      const firstId = enabledVisible[0].id;
      patchUi({ focusId: firstId });
      focusRowById(firstId);
    } else if (e.key === "Enter") {
      e.preventDefault();
    }
  }, [activeUi.query, enabledVisible, patchUi, focusRowById]);

  const handleRefresh = React.useCallback(() => {
    if (s.busy || s.loading) return;
    if (typeof document !== "undefined" &&
        (document.activeElement === refreshRef.current || document.activeElement === retryBtnRef.current)) {
      pendingFocusRef.current = "refresh";
    }
    patchUi({ confirmedId: null });
    m.refresh();
  }, [m, s.busy, s.loading, patchUi]);

  const handleOpen = React.useCallback(async () => {
    if (!canOpen || m.get().busy) return;
    const targetId = s.choice;
    const targetModel = m;
    const seq = ++openSeqRef.current;
    if (typeof document !== "undefined" &&
        (document.activeElement === openBtnRef.current || document.activeElement === retryBtnRef.current)) {
      pendingFocusRef.current = "open";
    }
    patchUi({ openingId: targetId, confirmedId: null });
    const ok = await m.open();
    if (modelRef.current !== targetModel || openSeqRef.current !== seq) return;
    if (ok && targetModel.get().current === targetId) {
      patchUi({ openingId: null, confirmedId: targetId, focusId: targetId });
    } else {
      patchUi({ openingId: null, confirmedId: null });
    }
  }, [canOpen, m, s.choice, patchUi]);

  const handleAlertRetry = React.useCallback(() => {
    if (s.problem === "read") handleRefresh();
    else if (s.problem === "open") handleOpen();
  }, [s.problem, handleRefresh, handleOpen]);

  const countText = isFiltering
    ? `${visibleRows.length} / ${s.rows.length}`
    : String(s.rows.length);

  const renderStatusLine = (kindClass, label, row, note, noteClass) => {
    const showDetail = Boolean(row && row.detail && duplicateLabels.has(row.label));
    const codeText = row && row.code != null ? String(row.code) : "";
    const fullTitle = row ? [codeText, row.label, row.detail].filter(Boolean).join(" · ") : undefined;
    return h("div", { className: "ls-status-line " + kindClass },
      h("span", { className: "ls-status-k" }, label),
      row
        ? h("span", { className: "ls-status-v", title: fullTitle },
            codeText ? h("span", { className: "ls-code-chip" }, codeText) : null,
            h("strong", { className: "ls-status-name" }, row.label),
            showDetail ? h("span", { className: "ls-status-detail" }, row.detail) : null,
            note ? h("span", { className: "ls-status-note" + (noteClass ? " " + noteClass : "") }, note) : null)
        : h("span", { className: "ls-status-v ls-status-muted" }, w.none)
    );
  };

  let secondaryStatus = null;
  if (s.busy && openingRow) {
    secondaryStatus = renderStatusLine("ls-status-opening", w.opening, openingRow, null);
  } else if (hasPendingChoice) {
    secondaryStatus = renderStatusLine(
      chosenVisible ? "ls-status-target" : "ls-status-hidden",
      chosenVisible ? w.willOpen : w.chosen,
      chosen,
      chosenVisible ? null : w.hiddenChoice
    );
  }

  let currentNote = null;
  let currentNoteClass = "";
  if (current && isFiltering && !currentVisible) {
    currentNote = w.currentHidden;
  } else if (confirmedRow && !secondaryStatus) {
    currentNote = h(React.Fragment, null, CheckIcon, h("span", null, w.opened));
    currentNoteClass = "ls-status-note-done";
  }

  const noRows = !s.rows.length;
  const noMatches = !noRows && !visibleRows.length;
  const retryDisabled = s.problem === "read" ? (s.busy || s.loading) : !canOpen;

  const listBody = noRows
    ? h("div", { className: "ls-empty" },
        h("p", { className: "ls-empty-text" }, s.loading ? w.loading : s.problem ? w.retry : w.empty))
    : noMatches
      ? h("div", { className: "ls-empty ls-empty-search" },
          h("p", { className: "ls-empty-text" }, w.noResults),
          h("button", {
            type: "button",
            className: "ls-clear-btn",
            "data-do": "clear",
            onClick: handleClearSearch
          }, w.clear))
      : visibleRows.map(r => h(RowItem, {
          key: r.id,
          row: r,
          live: s.current === r.id,
          selected: s.choice === r.id,
          opening: Boolean(s.busy && openingRow && openingRow.id === r.id),
          busy: s.busy,
          needle,
          tabIndex: r.id === rovingId ? 0 : -1,
          words: w,
          onSelect: handleSelect,
          onFocusRow: handleFocusRow,
          onKeyDownRow: handleRowKeyDown
        }));

  return h("section", { className: "ls-panel", "aria-label": w.title },
    h("header", { className: "ls-head" },
      h("div", { className: "ls-head-top" },
        h("div", { className: "ls-head-title" },
          h("h1", null,
            w.title,
            h("span", { className: "ls-number" }, countText)),
          h("p", null, w.hint)),
        h("button", {
          ref: refreshRef,
          className: "ls-refresh",
          type: "button",
          "data-do": "refresh",
          disabled: s.busy || s.loading,
          onClick: handleRefresh
        }, RefreshIcon, h("span", null, s.loading ? w.loading : w.refresh)),
        onClose && h("button", {
          className: "ls-dismiss", type: "button", "aria-label": closeLabel, title: closeLabel, onClick: onClose
        }, closeIcon)),
      h("div", { className: "ls-toolbar" },
        h("div", { className: "ls-search-wrap" },
          SearchIcon,
          h("input", {
            ref: searchRef,
            className: "ls-search",
            type: "search",
            value: activeUi.query,
            placeholder: w.search,
            "aria-label": w.search,
            autoComplete: "off",
            spellCheck: false,
            onChange: handleSearchChange,
            onKeyDown: handleSearchKeyDown
          }),
          activeUi.query
            ? h("button", {
                type: "button",
                className: "ls-search-clear",
                "aria-label": w.clear,
                title: w.clear,
                onClick: handleClearSearch
              }, ClearIcon)
            : null))),
    s.problem && h("div", { role: "alert", className: "ls-alert" },
      h("span", { className: "ls-alert-body" },
        AlertIcon,
        h("span", { className: "ls-alert-msg" }, w[s.problem + "Error"])),
      h("button", {
        ref: retryBtnRef,
        type: "button",
        className: "ls-alert-retry",
        "data-do": "retry",
        disabled: retryDisabled,
        onClick: handleAlertRetry
      }, w.retryAction)),
    h("div", {
      ref: listRef,
      className: "ls-rows",
      role: "group",
      "aria-label": w.list,
      "aria-busy": s.loading
    }, listBody),
    h("footer", { className: "ls-foot" },
      h("div", { className: "ls-info ls-status", role: "status", "aria-live": "polite" },
        renderStatusLine(
          "ls-status-live",
          w.inUse,
          current,
          currentNote,
          currentNoteClass
        ),
        secondaryStatus),
      h("button", {
        ref: openBtnRef,
        className: "ls-primary",
        "data-do": "open",
        type: "button",
        disabled: !canOpen,
        onClick: handleOpen
      }, s.busy ? w.waiting : w.open))
  );
}
