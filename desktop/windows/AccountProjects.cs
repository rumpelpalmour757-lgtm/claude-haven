using Microsoft.Win32.SafeHandles;

namespace Cage.Windows;

// The launcher selects both the local directory and the recipients. No
// guest supplies a path or account identifier. Nothing is checked by default.
internal sealed class AccountRecipients : Form
{
    private readonly CheckedListBox accounts = new() { Dock = DockStyle.Fill, CheckOnClick = true, HorizontalScrollbar = true };
    internal AccountEnvironment[] Selected => accounts.CheckedItems.Cast<AccountEnvironment>().ToArray();

    internal AccountRecipients(AccountEnvironment[] candidates, string? directory, AccountProjectPlan plan)
    {
        bool tile = directory == null;
        Text = tile ? "并排打开桌面" : "共享本机项目";
        StartPosition = FormStartPosition.CenterParent;
        FormBorderStyle = FormBorderStyle.Sizable;
        MinimizeBox = MaximizeBox = ShowInTaskbar = false;
        AutoScaleMode = AutoScaleMode.Dpi;
        AutoScaleDimensions = new SizeF(96, 96);
        ClientSize = new Size(540, tile ? 350 : 450);
        MinimumSize = new Size(460, tile ? 300 : 395);
        var grid = new TableLayoutPanel { Dock = DockStyle.Fill, Padding = new Padding(16), RowCount = 5, ColumnCount = 1 };
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.Absolute, tile ? 0 : 64));
        grid.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        grid.Controls.Add(new Label { AutoSize = true, Dock = DockStyle.Top,
            Text = tile ? "选择两个已打开的账号窗口，在这个屏幕上并排显示。" :
            "选中窗口会切到此项目，修改和删除都会影响本机原件。请先保存文件，不要共享登录资料或密钥。\n\n同时修改同一文件可能互相覆盖。并行开发请用不同的工作目录。取消勾选不会撤回旧授权，请到各窗口的项目列表移除。" }, 0, 0);
        if (!tile) grid.Controls.Add(new TextBox { ReadOnly = true, Multiline = true, ScrollBars = ScrollBars.Vertical,
            Dock = DockStyle.Fill, Text = directory }, 0, 1);
        accounts.Items.AddRange(candidates);
        grid.Controls.Add(accounts, 0, 2);
        var confirm = new Button { Text = tile ? "并排显示" : "授权读写并打开", AutoSize = true, Enabled = false, DialogResult = DialogResult.OK };
        var cancel = new Button { Text = "取消", DialogResult = DialogResult.Cancel, AutoSize = true };
        var buttons = new FlowLayoutPanel { AutoSize = true, FlowDirection = FlowDirection.RightToLeft, Dock = DockStyle.Fill };
        buttons.Controls.Add(cancel);
        buttons.Controls.Add(confirm);
        grid.Controls.Add(buttons, 0, 4);
        var review = new CheckBox { AutoSize = true, Visible = false };
        grid.Controls.Add(review, 0, 3);
        review.CheckedChanged += (_, _) => {
            plan.Acknowledge(review.Checked ? Selected : []);
            confirm.Enabled = plan.Allows(Selected, tile);
        };
        accounts.ItemCheck += (_, e) => {
            // ItemCheck fires before CheckedItems reflects the new selection.
            int count = accounts.CheckedItems.Count + (e.NewValue == CheckState.Checked ? 1 : -1);
            review.Checked = false;
            review.Visible = !tile && count > 1;
            review.Text = $"允许这 {count} 个环境同时读写同一份文件";
            confirm.Enabled = tile ? count == 2 : count == 1;
        };
        CancelButton = cancel;
        Controls.Add(grid);
    }
}

internal sealed partial class MainWindow
{
    private bool managingOpenAccounts;

    private async Task ManageOpenAccounts(string generation, bool tile)
    {
        // Picker focus changes and repeated native calls must not dispatch a
        // second batch while the first one's mounts are still being confirmed.
        if (managingOpenAccounts) throw new InvalidOperationException();
        managingOpenAccounts = true;
        var epoch = pageEpoch;
        try { await ChooseOpenAccounts(generation, tile, epoch); }
        catch (InvalidDataException error) when (pageEpoch == epoch && !IsDisposed && !allowQuit)
        {
            MessageBox.Show(this, error.Message, WindowTitle);
        }
        finally { managingOpenAccounts = false; }
    }

    private async Task ChooseOpenAccounts(string generation, bool tile, long epoch)
    {
        var available = openAccounts.Windows.Where(pair => pair.Session.Available)
            .ToDictionary(pair => pair.Account, pair => pair.Session);
        if (available.Count < (tile ? 2 : 1))
        {
            MessageBox.Show(this, tile ? "请先打开两个独立账号窗口。" : "请先打开并解锁需要共享项目的独立环境。", WindowTitle);
            return;
        }
        var candidates = available.Keys.ToArray();
        var plan = new AccountProjectPlan(candidates);
        AccountEnvironment[] targets;
        string? folder = null;
        SafeFileHandle? selected = null;
        string[] results;
        try
        {
            pickerOpen = true;
            try
            {
                if (!tile)
                {
                    using var picker = new FolderBrowserDialog { Description = "选择要共享的项目目录", UseDescriptionForTitle = true };
                    if (picker.ShowDialog(this) != DialogResult.OK) return;
                    folder = AccountPipe.ValidateWorkspace(picker.SelectedPath);
                    selected = Backend.OpenProjectFolder(folder);
                }
                using var confirm = new AccountRecipients(candidates, folder, plan);
                if (confirm.ShowDialog(this) != DialogResult.OK) return;
                targets = confirm.Selected;
                if (!plan.Allows(targets, tile)) return;
            }
            finally { pickerOpen = false; }

            await VerifyLauncher(generation);
            if (pageEpoch != epoch) return;
            // Confirm the selected directory still exists under the same name.
            // Dispose the pin before displaying results, even on a failed mount.
            using var pin = folder == null ? null : Backend.OpenProjectFolder(AccountPipe.ValidateWorkspace(folder), selected);
            var area = Screen.FromControl(this).WorkingArea;
            results = await Task.WhenAll(targets.Select(async (account, index) => {
                var window = available[account];
                if (!await window.IO.WaitAsync(TimeSpan.FromSeconds(5), lifetime.Token)) return account.Name + " · 正忙，请稍后再选";
                try
                {
                    if (epoch != pageEpoch || openAccounts.Find(account) != window || !window.Available)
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
        }
        finally { selected?.Dispose(); }

        if (epoch != pageEpoch || allowQuit || IsDisposed || tile && results.All(s => s.EndsWith("已并排显示", StringComparison.Ordinal))) return;
        await VerifyLauncher(generation);
        if (epoch == pageEpoch)
            MessageBox.Show(this, string.Join(Environment.NewLine, results), tile ? "桌面排列" : "项目共享结果");
    }
}
