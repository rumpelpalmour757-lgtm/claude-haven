// Both endpoints must agree. Older servers and isolated VMs do not support
// sharing a session with another account.
export function terminalHandoffEnabled({ standard, singleDesktop, isolated, registry }) {
  return standard === true && !singleDesktop && !isolated &&
    registry?.terminal_handoff === true && registry.single_desktop === false &&
    !registry.isolated && !registry.legacy_conflict && Array.isArray(registry.accounts);
}

// An explicit false means "wait" to the server. Keep "ask" on automatic
// assignment unless the user has overridden it in the new terminal menu.
export function terminalHandoffChoice({ allowed, account, policy, checked, manual }) {
  if (!allowed) return false;
  if (account === "auto" && policy === "ask" && !manual && !checked) return undefined;
  return checked === true;
}

export function eligibleAutoAccounts(accounts) {
  return Array.isArray(accounts)
    ? accounts.filter((account) => account.enabled && account.status === "ready")
    : [];
}

export function autoSelectionUnavailable(accounts) {
  return Array.isArray(accounts) && eligibleAutoAccounts(accounts).length === 0;
}

export function defaultTerminalAccount(accounts, manualOnly = false) {
  if (manualOnly) return "login";
  if (!Array.isArray(accounts)) return "auto";
  if (eligibleAutoAccounts(accounts).length > 0) return "auto";
  return accounts.find((account) => account.status === "ready")?.id || "login";
}

export function reconcileTerminalAccount({ account, accounts, manual, manualOnly = false, requireReselection = false }) {
  if (manualOnly) {
    // An outdated selection must never silently start a different account.
    return manual && Array.isArray(accounts) && accounts.some(a => a.id === account)
      ? account : "login";
  }
  if (!Array.isArray(accounts)) return account;
  if (!manual) return defaultTerminalAccount(accounts);
  if (account === "login") return "login";
  if (account === "auto") {
    return eligibleAutoAccounts(accounts).length > 0
      ? "auto"
      : defaultTerminalAccount(accounts);
  }
  if (accounts.some((item) => item.id === account)) return account;
  return requireReselection ? "login" : defaultTerminalAccount(accounts);
}
