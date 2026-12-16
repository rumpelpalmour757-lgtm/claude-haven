// Account status reads and lock requests share one state object, so that a
// status read begun before or during a lock never shows the old workspace
// again. Only a read begun after every lock request has ended may decide.
export const newStatusState = () => ({ sequence: 0, locks: 0 });

// Lock and suspend both hide the workspace until the controller answers.
export const coversWorkspace = (action) => action === "lock" || action === "suspend";

// Starts a status read. The returned check says whether its result may still
// be applied: no newer read, write or lock has started or ended since, and no
// lock request is in flight.
export function beginRead(state) {
  const started = ++state.sequence;
  return () => started === state.sequence && state.locks === 0;
}

const settle = (state) => {
  state.locks -= 1;
  // Reads begun while the request was in flight are stale on either outcome.
  state.sequence += 1;
};

// Locking can take effect on the controller before its reply fails, for
// example when saving the locked state fails or the connection drops. The
// old workspace is covered before the request is sent and stays covered when
// it fails; only a status read begun after the request ended may show it
// again, and while offline it stays covered.
export async function lockAccount({ state, request, cover, reconcile }) {
  state.locks += 1;
  state.sequence += 1;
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

// The account status logic of AccountProvider. The provider passes its React
// state setters; tests pass recorders and a controlled API, so both run this
// same code.
export function createAccountController({
  api,
  setAccount,
  setError,
  setRecovery,
  setDeviceCheck,
  setDeviceNotice,
  setLogoutNotice,
}) {
  const state = newStatusState();
  const refresh = async () => {
    const applicable = beginRead(state);
    try {
      const value = await api("/account");
      if (applicable()) {
        setAccount(value);
        setError("");
      }
      return value;
    } catch (e) {
      if (applicable()) {
        if (e.status === 401 || e.status === 423) {
          setAccount(null);
          setRecovery(null);
          setDeviceCheck(null);
        }
        setError(e.message);
      }
      throw e;
    }
  };
  const act = async (action, input = {}) => {
    if (action === "logout") {
      // Stop can fail after the lock has committed. Drop stale state on
      // either outcome, then ask the controller for the actual lock state.
      let result;
      try {
        result = await api("/account/logout", input);
        setLogoutNotice(result.error ? lockedNotice : "");
        return result;
      } catch (e) {
        setLogoutNotice(logoutFailedNotice);
        throw e;
      } finally {
        setAccount(null);
        setRecovery(null);
        setDeviceCheck(null);
        setDeviceNotice("");
        await refresh().catch(() => {});
      }
    }
    if (coversWorkspace(action)) {
      // A status read started before or during the lock must not show the
      // old workspace again; a read started after it decides.
      return lockAccount({
        state,
        cover: () => setAccount((value) => value && { ...value, unlocked: false }),
        request: async () => {
          const value = await api(`/account/${action}`, input);
          setAccount(value);
          return value;
        },
        reconcile: () => refresh(),
      });
    }
    const current = ++state.sequence;
    const value = await api(`/account/${action}`, input);
    const { recovery_key: recoveryKey, ...view } = value;
    if (recoveryKey) {
      // A status read started during this write must not replace its result or
      // discard the only response containing the newly generated secret.
      ++state.sequence;
      setRecovery({ key: recoveryKey, binding: view.device_binding, username: view.username, reset: action === "recovery-reset" });
      setAccount(view);
    } else if (state.sequence === current) setAccount(view);
    return value;
  };
  // A 423 can follow a controller restart or directory change. Do not
  // auto-unlock using the previous account's cached Keychain status.
  const locked = () => {
    setDeviceCheck(null);
    setAccount((previous) => (previous ? { ...previous, unlocked: false } : previous));
    refresh().catch(() => {});
  };
  return { state, refresh, act, locked };
}
