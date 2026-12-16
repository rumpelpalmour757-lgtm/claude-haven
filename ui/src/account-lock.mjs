// Locking can take effect on the controller before its reply fails, for
// example when saving the locked state fails or the connection drops. The
// old workspace is covered before the request is sent and stays covered when
// it fails; only a fresh status read may show it again.
export async function lockAccount({ request, cover, reconcile }) {
  cover();
  try {
    return await request();
  } catch (error) {
    try {
      await reconcile();
    } catch {
      /* Offline: keep the workspace covered. */
    }
    throw error;
  }
}
