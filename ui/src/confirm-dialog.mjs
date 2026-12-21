// Own the current request synchronously, even if React batches two prompts
// into one render. Only the dialog the user saw may answer that request.
export function createConfirmDialogs(publish) {
  let current = null;
  const show = dialog => {
    current = dialog;
    publish(dialog);
  };
  return {
    confirm(options) {
      if (current) return Promise.resolve(false);
      return new Promise(resolve => show({ ...options, resolve }));
    },
    quit(options) {
      if (current?.pending || current?.quitting) return;
      // A file poll may be awaiting this answer. Never abandon its promise
      // or interpret a later exit choice as permission to reveal a file.
      current?.resolve(false);
      show({ ...options, quitting: true });
    },
    check(dialog, checked) {
      if (dialog && dialog === current && !dialog.pending) show({ ...dialog, checked });
    },
    async finish(dialog, value) {
      if (!dialog || dialog !== current || dialog.pending) return;
      if (value === true && dialog.submit) {
        show({ ...dialog, pending: true, error: "" });
        try { await dialog.submit(); }
        catch (error) {
          show({ ...dialog, pending: false, error: error.message });
          return;
        }
      }
      show(null);
      dialog.resolve(value === true && dialog.check ? { checked: Boolean(dialog.checked) } : value);
    },
  };
}
