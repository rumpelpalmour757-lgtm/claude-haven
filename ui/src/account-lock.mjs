// Account status reads, lock requests and account writes share one state
// object. A status read begun before or during a lock never shows the old
// workspace again; only a read begun after every lock request has ended may
// decide. epoch counts the changes that make an account write begun earlier
// stale: a lock, suspend or logout starting, the account becoming locked, the
// session ending, or the status showing another account. binding and unlocked
// are the last status the provider applied, never what a write reply claims.
export const newStatusState = () => ({ sequence: 0, locks: 0, epoch: 0, binding: undefined, unlocked: false });

// Lock, suspend and logout hide the workspace and any recovery key page until
// the controller answers.
export const coversWorkspace = (action) => action === "lock" || action === "suspend" || action === "logout";

// Starts a status read. The returned check says whether its result may still
// be applied: no newer read, write or lock has started or ended since, and no
// lock request is in flight.
export function beginRead(state) {
  const started = ++state.sequence;
  return () => started === state.sequence && state.locks === 0;
}

// Records a status the provider applied (null once the session has ended).
// Returns true when it makes earlier account writes stale.
export function observeStatus(state, view) {
  const binding = view ? view.device_binding ?? "" : null;
  const unlocked = Boolean(view?.unlocked);
  const changed = binding !== state.binding || (state.unlocked && !unlocked);
  if (changed) state.epoch += 1;
  state.binding = binding;
  state.unlocked = unlocked;
  return changed;
}

// An account write remembers which account, session state and action it was
// started for. Its reply may be used only while that still holds.
export const beginOperation = (state, action) => ({ epoch: state.epoch, binding: state.binding, action });
export const operationCurrent = (state, operation) =>
  operation.epoch === state.epoch && state.locks === 0 && operation.binding === state.binding;

// The recovery key page is shown only for the account the last applied status
// names, never while a lock request is in flight, and outside a password reset
// only while that account is open. Render uses this directly, so no frame can
// show a key the effects have not cleared yet.
export const visibleRecovery = (state, recovery, account) =>
  recovery && account && state.locks === 0 && recovery.binding === state.binding &&
  recovery.binding === account.device_binding && (recovery.reset || account.unlocked)
    ? recovery
    : null;

// A notice that a key result went stale is shown only to the account it
// belongs to. It never holds the key.
export const visibleMissedRecovery = (missed, account) =>
  missed && account && missed.binding === account.device_binding ? missed : null;

const settle = (state) => {
  state.locks -= 1;
  // Reads begun while the request was in flight are stale on either outcome.
  state.sequence += 1;
};

// Locking can take effect on the controller before its reply fails, for
// example when saving the locked state fails or the connection drops. The
// old workspace is covered before the request is sent and stays covered when
// it fails; only a status read begun after the request ended may show it
// again, and while offline it stays covered. Writes begun before the lock
// are stale from the moment it starts, whatever the lock request returns.
export async function lockAccount({ state, request, cover, reconcile }) {
  state.locks += 1;
  state.sequence += 1;
  state.epoch += 1;
  cover();
  let value;
  try {
    value = await request();
  } catch (error) {
    settle(state);
    try {
      await reconcile();
    } catch {
      cover();
    }
    throw error;
  }
  settle(state);
  return value;
}

const lockedNotice = "账户已锁定，但环境未停止。请检查存储和后台任务。";
const logoutFailedNotice = "退出未完成，请核对账户和后台任务状态。";
// Shown, and translated, by account.jsx; they never contain the key.
export const staleRecoveryNotice = "账户状态在生成恢复密钥时发生了变化，结果没有显示，原来的密钥可能已失效。请验证账户密码后重新生成恢复密钥。";
export const staleResetNotice = "账户状态在重置密码时发生了变化，结果没有显示，密码可能已改为你刚设置的新密码。请用新密码登录后重新生成恢复密钥。";
// A lock or logout that took effect may still not have been saved, so a
// restart can bring back an open account or a working quick login. A failed
// request may also not have reached the controller at all, so these notices
// only say the lock or logout was not confirmed as saved, never that saving
// failed. The lock screen keeps saying so for the account the request was
// started for until that account is open again or, with a controller that
// reports lock_save_state, a status read begun after the request reports the
// lock as saved.
export const lockSaveNotice = "本次锁定未能确认保存。重启 Cage 后请检查账户是否仍为锁定状态，必要时再锁定一次。";
export const logoutSaveNotice = "本次退出未能确认保存。重启 Cage 后快捷登录可能仍有效，请检查账户状态，必要时重新登录并退出。";
const savesLock = (action) => action === "lock" || action === "logout";
// The controller's lock save state (internal/workbench/account_store.go),
// which survives a page reload, is shown as the matching translated notice.
const lockSaveStates = { lock_unsaved: lockSaveNotice, logout_unsaved: logoutSaveNotice };
export const visibleLockNotice = (notice, account) => {
  if (!account || account.unlocked) return null;
  const reported = lockSaveStates[account.lock_save_state];
  if (reported) return reported;
  // Warning text without a code is shown as sent.
  if (account.lock_save_warning && !account.lock_save_state) return account.lock_save_warning;
  if (!notice || notice.binding !== account.device_binding) return null;
  return notice.action === "logout" ? logoutSaveNotice : lockSaveNotice;
};
const staleNotice = (action) => (action === "recovery-reset" ? staleResetNotice : staleRecoveryNotice);

// The account status logic of AccountProvider. The provider passes its React
// state setters; tests pass recorders and a controlled API, so both run this
// same code.
export function createAccountController({
  api,
  setAccount,
  setError,
  setRecovery,
  setMissedRecovery,
  setDeviceCheck,
  setDeviceNotice,
  setLogoutNotice,
  setLockNotice = () => {},
}) {
  const state = newStatusState();
  // A recovery key whose reply was current but which no status read begun
  // after the reply has confirmed yet. It lives only here, in memory.
  let pending = null;
  const miss = (operation) => setMissedRecovery({ binding: operation.binding, action: operation.action });
  // Earlier writes went stale: drop an unconfirmed key and any key page.
  const invalidate = () => {
    if (pending) {
      pending.result = "missed";
      miss(pending.operation);
      pending = null;
    }
    setRecovery(null);
  };
  // Only the account a notice belongs to being open again ends it.
  const endLockNotice = (binding) => setLockNotice((notice) => (notice && notice.binding === binding ? null : notice));
  // Only statuses the provider applies get here: reads begun after every
  // lock request ended, and replies of writes still current. A status that
  // carries lock_save_state comes from a controller that tracks lock saves,
  // so it decides for its account; without the field (an older controller)
  // only the account being open again ends a notice.
  const apply = (view) => {
    if (observeStatus(state, view)) invalidate();
    if (view?.unlocked || view?.lock_save_state === "ok") endLockNotice(view.device_binding ?? "");
    setAccount(view);
  };
  // Shows a pending key once a status read begun after its reply finds the
  // same account, still in the state the action leaves it in.
  const confirm = (view) => {
    if (!pending) return;
    const { operation, recovery } = pending;
    const holds = operationCurrent(state, operation) && view.device_binding === operation.binding && (recovery.reset || view.unlocked);
    pending.result = holds ? "shown" : "missed";
    pending = null;
    if (!holds) {
      miss(operation);
      return;
    }
    setMissedRecovery((missed) => (missed?.binding === operation.binding ? null : missed));
    setRecovery(recovery);
  };
  const refresh = async () => {
    const applicable = beginRead(state);
    try {
      const value = await api("/account");
      if (applicable()) {
        apply(value);
        setError("");
        confirm(value);
      }
      return value;
    } catch (e) {
      if (applicable()) {
        if (e.status === 401 || e.status === 423) {
          if (observeStatus(state, null)) invalidate();
          setAccount(null);
          setRecovery(null);
          setDeviceCheck(null);
        }
        setError(e.message);
      }
      throw e;
    }
  };
  // Covers the workspace and the key page in the same step.
  const cover = () => {
    invalidate();
    setAccount((value) => value && { ...value, unlocked: false });
  };
  // Wraps a lock or logout request: a failure records a notice for the
  // account the request was started for, before any status read can run.
  // Any failure does, as the lock may have taken effect even when the reply
  // was lost; the notice says only that the lock was not confirmed as saved,
  // and a later status from a controller that tracks lock saves decides.
  const noteSave = (action, request) => {
    const binding = state.binding;
    return async () => {
      try {
        return await request();
      } catch (e) {
        setLockNotice({ binding, action });
        throw e;
      }
    };
  };
  const act = async (action, input = {}) => {
    if (action === "logout") {
      // Stop can fail after the lock has committed. Drop stale state on
      // either outcome, then ask the controller for the actual lock state.
      const result = await lockAccount({
        state,
        cover,
        request: noteSave(action, async () => {
          try {
            const value = await api("/account/logout", input);
            setLogoutNotice(value.error ? lockedNotice : "");
            return value;
          } catch (e) {
            setLogoutNotice(logoutFailedNotice);
            throw e;
          } finally {
            if (observeStatus(state, null)) invalidate();
            setAccount(null);
            setRecovery(null);
            setDeviceCheck(null);
            setDeviceNotice("");
          }
        }),
        reconcile: () => refresh(),
      });
      await refresh().catch(() => {});
      return result;
    }
    if (coversWorkspace(action)) {
      // A status read started before or during the lock must not show the
      // old workspace again; a read started after it decides.
      const request = async () => {
        const value = await api(`/account/${action}`, input);
        apply(value);
        return value;
      };
      return lockAccount({
        state,
        cover,
        request: savesLock(action) ? noteSave(action, request) : request,
        reconcile: () => refresh(),
      });
    }
    const operation = beginOperation(state, action);
    const current = ++state.sequence;
    const value = await api(`/account/${action}`, input);
    const { recovery_key: recoveryKey, ...view } = value;
    if (!recoveryKey) {
      if (state.sequence === current && operationCurrent(state, operation)) apply(view);
      return value;
    }
    // A status read started during this write must not replace its result or
    // discard the only response containing the newly generated secret.
    ++state.sequence;
    // The reply's own account fields never prove it is current: only the
    // account and session state this write started under, as status reads
    // and locks have tracked them since, decide.
    if (!operationCurrent(state, operation) || view.device_binding !== operation.binding) {
      miss(operation);
      refresh().catch(() => {});
      throw new Error(staleNotice(action));
    }
    const entry = { operation, result: "pending", recovery: { key: recoveryKey, binding: operation.binding, username: view.username, reset: action === "recovery-reset" } };
    pending = entry;
    // While offline the key waits here until a later status read confirms it.
    await refresh().catch(() => {});
    if (entry.result === "missed") throw new Error(staleNotice(action));
    return view;
  };
  // A 423 can follow a controller restart or directory change. Do not
  // auto-unlock using the previous account's cached Keychain status. An open
  // account becoming locked makes earlier writes stale; another 423 on the
  // lock screen does not, so a password reset there still completes.
  const locked = () => {
    if (state.unlocked) {
      state.unlocked = false;
      state.epoch += 1;
      invalidate();
    }
    setDeviceCheck(null);
    setAccount((previous) => (previous ? { ...previous, unlocked: false } : previous));
    refresh().catch(() => {});
  };
  return { state, refresh, act, locked };
}
