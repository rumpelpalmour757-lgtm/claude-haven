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
