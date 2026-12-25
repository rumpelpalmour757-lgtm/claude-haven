// Test window. Imitates a desktop client that is single-instance per session and can stay resident.
using System; using System.Drawing; using System.Threading; using System.Windows.Forms;
using System.Security.AccessControl; using System.Security.Principal;
static class P {
  [STAThread] static void Main(string[] a) {
    bool single = Array.IndexOf(a, "--single") >= 0, resident = Array.IndexOf(a, "--resident") >= 0;
    EventWaitHandle ev = null;
    if (single) {
      var s = new EventWaitHandleSecurity();
      s.AddAccessRule(new EventWaitHandleAccessRule(new SecurityIdentifier(WellKnownSidType.WorldSid, null), EventWaitHandleRights.FullControl, AccessControlType.Allow));
      bool created; ev = new EventWaitHandle(false, EventResetMode.AutoReset, "Local\\LvProbeSingle", out created, s);
      if (!created) { ev.Set(); return; }
    }
    var f = new Form { Text = "probe", Width = 520, Height = 340, StartPosition = FormStartPosition.CenterScreen };
    f.Controls.Add(new TextBox { Multiline = true, Dock = DockStyle.Fill });
    f.FormClosing += (o, e) => { if (resident && e.CloseReason == CloseReason.UserClosing) { e.Cancel = true; f.Hide(); } };
    f.Shown += (o, e) => f.Activate();
    if (ev != null) { var t = new Thread(() => { while (true) { ev.WaitOne(); f.BeginInvoke((Action)(() => { f.Show(); f.TopMost = true; f.TopMost = false; f.Activate(); })); } }); t.IsBackground = true; t.Start(); }
    Application.Run(f);
  }
}
