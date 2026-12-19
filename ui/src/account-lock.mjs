// Account status reads, lock requests and account writes share one state
// object. A status read begun before or during a lock never shows the old
// workspace again; only a read begun after every lock request has ended may
// decide. epoch counts the changes that make an account write begun earlier
// stale: a lock, suspend or logout starting, the account becoming locked, the
// session ending, or the status showing another account. binding and unlocked
// are the last status the provider applied, never what a write reply claims.
// covered says a lock, suspend or logout has covered the workspace and no
// status has been applied since.
export const newStatusState = () => ({ sequence: 0, locks: 0, epoch: 0, generation: 0, binding: undefined, unlocked: false, covered: false });

// Tracks the mounted AccountProvider's current session snapshot so api.js can
// attach request-start provenance to global account events (423/401) without
// introducing circular imports or DOM dependencies into account-lock.mjs.
const activeSessionGetters = [];
export function registerActiveAccountSession(getter) {
  if (typeof getter !== "function") return () => {};
  // A remount can reuse both the same binding and the initial generation.
  const registration = { getter, id: Symbol("account-owner") };
  activeSessionGetters.push(registration);
  return () => {
    const index = activeSessionGetters.lastIndexOf(registration);
    if (index !== -1) activeSessionGetters.splice(index, 1);
  };
}
export function getActiveAccountSession() {
  const owner = activeSessionGetters.at(-1);
  const snapshot = owner?.getter();
  return snapshot ? { ...snapshot, owner: owner.id } : null;
}

// Lock, suspend and logout hide the workspace and any recovery key page until
// the controller answers.
export const coversWorkspace = (action) => action === "lock" || action === "suspend" || action === "logout";

// The account as the controller's status shows it once locked: no name,
// avatar or migration details (viewFor in internal/workbench), and after a
// manual lock or logout the account's own sign-in is required again. A cover,
// or a 423 from another request, shows this until a status read decides, so
// AccountGate neither keeps the name on the lock screen nor resumes a trusted
// login or an automatic device unlock that the controller would refuse.
export const lockedView = (view) => view && {
  exists: view.exists,
  recovery_ready: view.recovery_ready,
  trusted_local: view.trusted_local,
  trusted_login: view.trusted_login,
  device_binding: view.device_binding,
  devices: view.devices,
  background_running: view.background_running,
  username: "",
  unlocked: false,
  require_authentication: true,
};

// Starts a status read. The returned check says whether its result may still
// be applied: no newer read, write or lock has started or ended since, and no
// lock request is in flight.
export function beginRead(state) {
  const started = ++state.sequence;
  return () => started === state.sequence && state.locks === 0;
}

// Records a status the provider applied (null once the session has ended).
// Returns true when it makes earlier account writes stale.
// generation additionally advances on false->true unlock transitions so a
// stale 423 from before unlock/re-login cannot lock a newly opened session.
export function observeStatus(state, view) {
  const binding = view ? view.device_binding ?? "" : null;
  const unlocked = Boolean(view?.unlocked);
  const unlockedChanged = unlocked !== state.unlocked;
  const changed = binding !== state.binding || (state.unlocked && !unlocked);
  if (changed) state.epoch += 1;
  if (changed || unlockedChanged) state.generation += 1;
  state.binding = binding;
  state.unlocked = unlocked;
  return changed;
}

// An account write remembers which account, session state and action it was
// started for. Its reply may be used only while that still holds.
export const beginOperation = (state, action) => ({ epoch: state.epoch, generation: state.generation, binding: state.binding, action });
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

// Identifies the account/session that currently owns the lock or recovery form.
// Routine refreshes for the same locked account (including a 423 re-check that
// returns the same binding) keep the same scope so active typing survives.
// Switching accounts, toggling between setup and unlock, or losing the session
// (401/logout/unlock) changes the scope so form inputs and recovery mode clear.
export const accountFormScope = (state, account) => {
  if (!account || account.unlocked) return null;
  const binding = typeof account.device_binding === "string" ? account.device_binding : "";
  const mode = account.trusted_local ? "trusted" : account.exists ? "existing" : "new";
  return `${state.epoch}:${binding}:${mode}`;
};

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
  state.generation += 1;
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

// A lock, suspend or logout covers the account menu that asked for it, so
// that menu can no longer show how the request ended. These fixed notices
// tell the user instead, never the reply's own text: the first three on the
// lock screen, the last two in the workspace's status line when the account
// is still open. account.jsx shows and translates them.
export const lockedNotice = "账户已锁定，但环境未停止。请检查存储和后台任务。";
export const logoutFailedNotice = "退出未完成，请核对账户和后台任务状态。";
export const lockFailedNotice = "锁定没有得到确认：账户可能没有锁定，或锁定状态没有保存。请检查连接和存储，必要时解锁后重新锁定。";
export const lockNotDoneNotice = "锁定没有完成，账户仍未锁定。请重试。";
export const logoutNotDoneNotice = "退出没有完成，账户仍未退出。请重试。";
// Shown, and translated, by account.jsx; they never contain the key.
export const staleRecoveryNotice = "账户状态在生成恢复密钥时发生了变化，结果没有显示，原来的密钥可能已失效。请验证账户密码后重新生成恢复密钥。";
export const staleResetNotice = "账户状态在重置密码时发生了变化，结果没有显示，密码可能已改为你刚设置的新密码。请用新密码登录后重新生成恢复密钥。";
const staleNotice = (action) => (action === "recovery-reset" ? staleResetNotice : staleRecoveryNotice);

// The account status logic of AccountProvider. The provider passes its React
// state setters; tests pass recorders and a controlled API, so both run this
// same code.
export function createAccountController({
  api,
  getConnectionId = () => "",
  setAccount,
  setError,
  setRecovery,
  setMissedRecovery,
  setDeviceCheck,
  setDeviceNotice,
  setLogoutNotice,
}) {
  const state = newStatusState();
  let active = true;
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
  const apply = (view) => {
    if (!active) return;
    if (observeStatus(state, view)) invalidate();
    state.covered = false;
    setAccount(view);
  };
  const eventDetail = (eventOrDetail) => {
    if (!eventOrDetail || typeof eventOrDetail !== "object") return null;
    if ("detail" in eventOrDetail) {
      return eventOrDetail.detail && typeof eventOrDetail.detail === "object" ? eventOrDetail.detail : null;
    }
    return "hasSessionSnapshot" in eventOrDetail || "connectionId" in eventOrDetail ? eventOrDetail : null;
  };
  const eventMatchesCurrent = (detail) => {
    if (!detail) return true; // Conservative fallback for unattributed events.
    const currentConnection = getConnectionId();
    if (detail.connectionId !== undefined && currentConnection && detail.connectionId !== currentConnection) {
      return false;
    }
    if (detail.hasSessionSnapshot) {
      return detail.generation === state.generation && detail.binding === state.binding;
    }
    return true;
  };
  // Final session expiration (401 / failed renewal): immediately invalidates
  // every in-flight status read so an older unlocked=true refresh cannot
  // rebound after the session ends, and clears stale account/form/notice state.
  const expireSession = (message = "") => {
    if (!active) return;
    state.sequence += 1;
    state.covered = false;
    const changed = observeStatus(state, null);
    if (!changed) {
      state.epoch += 1;
      state.generation += 1;
    }
    invalidate();
    setAccount(null);
    setRecovery(null);
    setDeviceCheck(null);
    setDeviceNotice("");
    setLogoutNotice("");
    if (message) setError(message);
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
  const showLocked = (reported) => {
    if (reported) apply(lockedView(reported));
    else {
      if (state.unlocked) {
        state.unlocked = false;
        state.epoch += 1;
        state.generation += 1;
        invalidate();
      }
      setAccount(lockedView);
    }
    setDeviceCheck(null);
  };
  const refresh = async () => {
    const applicable = beginRead(state);
    const generation = state.generation;
    // Requests can reach the server out of order. A superseded poll in the
    // same open session can be the first to observe a lock in another tab.
    // It may cover the workspace, never open it. Confirm with a fresh read.
    const checkConflict = (reported) => {
      if (!active || state.locks || state.covered || !state.unlocked || generation !== state.generation) return;
      if (reported?.unlocked && (reported.device_binding ?? "") === state.binding) return;
      showLocked(reported);
      refresh().catch(() => {});
    };
    try {
      const value = await api("/account");
      if (active && applicable()) {
        apply(value);
        setError("");
        confirm(value);
      } else checkConflict(value);
      return value;
    } catch (e) {
      if (active && applicable()) {
        if (e?.status === 401 || e?.sessionExpired) {
          expireSession(e.message);
        } else if (e?.status === 423) {
          showLocked();
          setError(e.message);
        } else {
          setError(e.message);
        }
      } else if (e?.status === 423) checkConflict();
      throw e;
    }
  };
  // Covers the workspace and the key page in the same step.
  const cover = () => {
    invalidate();
    state.covered = true;
    setAccount(lockedView);
  };
  // Lock, suspend and logout.
  const covering = async (action, input) => {
    if (action === "logout") {
      // Stop can fail after the lock has committed. Drop stale state on
      // either outcome, then ask the controller for the actual lock state.
      const result = await lockAccount({
        state,
        cover,
        request: async () => {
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
        },
        reconcile: () => refresh(),
      });
      await refresh().catch(() => {});
      return result;
    }
    // A status read started before or during the lock must not show the
    // old workspace again; a read started after it decides.
    return lockAccount({
      state,
      cover,
      request: async () => {
        const value = await api(`/account/${action}`, input);
        setLogoutNotice("");
        apply(value);
        return value;
      },
      reconcile: () => refresh(),
    });
  };
  // Runs once a lock, suspend or logout request has failed and its check
  // read is done. While the controller's status shows the account open the
  // workspace is back, and the account menu shows the notice in its status
  // line once it is mounted again; otherwise the lock screen shows it, where
  // logout has set its own.
  const failed = (action) => {
    if (state.unlocked && !state.covered) {
      setLogoutNotice("");
      setDeviceNotice(action === "logout" ? logoutNotDoneNotice : lockNotDoneNotice);
    } else if (action !== "logout") {
      setLogoutNotice(lockFailedNotice);
    }
  };
  const act = async (action, input = {}) => {
    if (coversWorkspace(action)) {
      try {
        return await covering(action, input);
      } catch (error) {
        failed(action);
        throw error;
      }
    }
    const operation = beginOperation(state, action);
    const current = ++state.sequence;
    let value;
    try {
      value = await api(`/account/${action}`, input);
    } catch (error) {
      if (
        active &&
        (error?.status === 401 || error?.sessionExpired) &&
        operationCurrent(state, operation) &&
        operation.generation === state.generation
      ) {
        expireSession(error.message);
      }
      throw error;
    }
    if (!active) return value;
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
  // Stale 423 events carrying an older session generation, binding or
  // connection are ignored so they cannot falsely lock another account.
  const locked = (eventOrDetail) => {
    if (!active) return;
    const detail = eventDetail(eventOrDetail);
    if (!eventMatchesCurrent(detail)) return;
    showLocked();
    if (detail?.path !== "/account") refresh().catch(() => {});
  };
  const expired = (eventOrDetail) => {
    if (!active) return;
    const detail = eventDetail(eventOrDetail);
    if (!eventMatchesCurrent(detail)) return;
    expireSession(detail?.message || "");
  };
  const setActive = (next) => {
    active = Boolean(next);
    if (!active) state.sequence += 1;
  };
  return { state, refresh, act, locked, expired, setActive };
}
