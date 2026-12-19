namespace Cage.Windows;

// Only the launcher may choose a local folder and recipient windows. Neither
// guest supplies a path or an account identifier. No defaults are checked.
internal sealed class AccountRecipients : Form
{
    private readonly CheckedListBox accounts = new() { Dock = DockStyle.Fill, CheckOnClick = true };
    internal AccountEnvironment[] Selected => accounts.CheckedItems.Cast<AccountEnvironment>().ToArray();

    internal AccountRecipients(AccountEnvironment[] candidates, string? directory)
    {
        bool tile = directory == null;
        Text = tile ? "并排打开桌面" : "共享本机项目";
        StartPosition = FormStartPosition.CenterParent;
        FormBorderStyle = FormBorderStyle.Sizable;
        MinimizeBox = MaximizeBox = ShowInTaskbar = false;
        AutoScaleMode = AutoScaleMode.Dpi;
        AutoScaleDimensions = new SizeF(96, 96);
        ClientSize = new Size(530, 410);
        MinimumSize = new Size(420, 340);
        var grid = new TableLayoutPanel { Dock = DockStyle.Fill, Padding = new Padding(16), RowCount = 4, ColumnCount = 1 };
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.Absolute, tile ? 0 : 64));
        grid.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.ColumnStyles.Add(new ColumnStyle(SizeType.Percent,100));
        grid.Controls.Add(new Label { AutoSize = true, MaximumSize = new Size(470, 0),
            Text = tile ? "选择两个已打开的账号窗口，在这个屏幕上并排显示。" :
            "勾选允许读写原文件的独立环境。修改和删除会影响本机和其他已授权环境。不要选择含有密钥或登录资料的目录。可在各自的项目列表中移除授权。" }, 0, 0);
        if (!tile) grid.Controls.Add(new TextBox { ReadOnly = true, Multiline = true, ScrollBars = ScrollBars.Vertical,
            Dock = DockStyle.Fill, Text = directory }, 0, 1);
        accounts.Items.AddRange(candidates);
        grid.Controls.Add(accounts, 0, 2);
        var confirm = new Button { Text = tile ? "并排显示" : "授权并打开项目", AutoSize = true, Enabled = false, DialogResult = DialogResult.OK };
        var cancel = new Button { Text = "取消", DialogResult = DialogResult.Cancel, AutoSize = true };
        var buttons = new FlowLayoutPanel { AutoSize = true, FlowDirection = FlowDirection.RightToLeft, Dock = DockStyle.Fill };
        buttons.Controls.Add(cancel);
        buttons.Controls.Add(confirm);
        grid.Controls.Add(buttons, 0, 3);
        accounts.ItemCheck += (_, e) => {
            int n = accounts.CheckedItems.Count + (e.NewValue == CheckState.Checked ? 1 : -1);
            confirm.Enabled = tile ? n == 2 : n > 0;
        };
        CancelButton = cancel;
        Controls.Add(grid);
    }
}

internal sealed partial class MainWindow
{
    private async Task ManageOpenAccounts(string generation, bool tile)
    {
        var epoch = pageEpoch;
        var available = openAccounts.Windows.Where(pair => pair.Session.Available)
            .ToDictionary(pair => pair.Account, pair => pair.Session);
        if (available.Count < (tile ? 2 : 1))
        {
            MessageBox.Show(this, tile ? "请先打开两个独立账号窗口。" : "请先打开并解锁需要共享项目的独立环境。", WindowTitle);
            return;
        }
        AccountEnvironment[] targets;
        string? folder = null;
        pickerOpen = true;
        try
        {
            if (!tile)
            {
                using var picker = new FolderBrowserDialog { Description = "选择要共享的项目目录", UseDescriptionForTitle = true };
                if (picker.ShowDialog(this) != DialogResult.OK) return;
                folder = AccountPipe.ValidateWorkspace(picker.SelectedPath);
            }
            using var confirm = new AccountRecipients(available.Keys.ToArray(), folder);
            if (confirm.ShowDialog(this) != DialogResult.OK) return;
            targets = confirm.Selected;
            if (targets.Length == 0 || (tile && targets.Length != 2)) return;
        }
        finally { pickerOpen = false; }
        await VerifyLauncher(generation);
        if (pageEpoch != epoch) return;
        var area = Screen.FromControl(this).WorkingArea;
        var results = await Task.WhenAll(targets.Select(async (account, index) => {
            var window = available[account];
            if (!await window.IO.WaitAsync(TimeSpan.FromSeconds(5), lifetime.Token)) return account.Name + " · 正忙，请稍后再选";
            try
            {
                if (!window.Available || openAccounts.Find(account) != window || epoch != pageEpoch)
                    return account.Name + " · 窗口已变化";
                AccountEnvironments.Local.Launch(account, Environment.ProcessPath!);
                window.Touched();
                string reply;
                if (tile)
                {
                    var region = AccountPipe.Half(area, index == 0);
                    reply = await window.Request("tile", null, region);
                }
                else reply = await window.Request("project", folder);
                return account.Name + " · " + (reply switch {
                    "shared" => "已授权并打开",
                    "shown" => "已并排显示",
                    "busy" => "环境正忙，请稍后重试",
                    "setup" => "请先完成初始化、解锁并启动虚拟机",
                    _ => "未确认，请在对应窗口检查"
                });
            }
            catch { return account.Name + " · 未确认，请在对应窗口检查"; }
            finally { window.IO.Release(); }
        }));
        if (epoch == pageEpoch && !allowQuit && !IsDisposed && (!tile || results.Any(s => !s.EndsWith("已并排显示", StringComparison.Ordinal))))
            MessageBox.Show(this, string.Join(Environment.NewLine, results), tile ? "桌面排列" : "项目共享结果");
    }
}
