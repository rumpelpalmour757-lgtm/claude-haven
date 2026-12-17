using System.Diagnostics;

namespace Cage.Windows;

internal sealed class AccountEnvironmentDialog : Form
{
    private readonly ListBox entries = new() { Dock = DockStyle.Fill, IntegralHeight = false, AccessibleName = "已有独立环境" };
    private readonly TextBox name = new() { Dock = DockStyle.Fill, MaxLength = 32, PlaceholderText = "例如 工作、个人", AccessibleName = "新环境名称" };
    private readonly Label note = new() { Dock = DockStyle.Fill, AutoSize = true, MaximumSize = new Size(490, 0) };
    private readonly Button open = new() { Text = "打开所选环境", AutoSize = true, Enabled = false };
    private readonly Button create = new() { Text = "新建并打开", AutoSize = true, Enabled = false };
    private readonly AccountEnvironments catalog = AccountEnvironments.Local;

    internal AccountEnvironmentDialog()
    {
        Text = $"{InterfaceLanguage.DisplayName} · 独立账号环境";
        Icon = Icon.ExtractAssociatedIcon(Environment.ProcessPath!) ?? SystemIcons.Application;
        StartPosition = FormStartPosition.CenterParent;
        ShowInTaskbar = false;
        MinimizeBox = MaximizeBox = false;
        FormBorderStyle = FormBorderStyle.FixedDialog;
        AutoScaleMode = AutoScaleMode.Dpi;
        AutoScaleDimensions = new SizeF(96,96);
        ClientSize = new Size(548,380);
        var grid = new TableLayoutPanel { Dock = DockStyle.Fill, ColumnCount = 2, RowCount = 4, Padding = new Padding(20) };
        grid.ColumnStyles.Add(new ColumnStyle(SizeType.Percent,100));
        grid.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.Percent,100));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        grid.Controls.Add(note,0,0);
        grid.SetColumnSpan(note,2);
        grid.Controls.Add(entries,0,1);
        grid.SetColumnSpan(entries,2);
        grid.Controls.Add(open,1,2);
        grid.Controls.Add(name,0,3);
        grid.Controls.Add(create,1,3);
        Controls.Add(grid);
        entries.SelectedIndexChanged += (_,_) => open.Enabled = entries.SelectedItem is AccountEnvironment;
        entries.DoubleClick += (_,_) => Open(false);
        name.TextChanged += (_,_) => create.Enabled = !string.IsNullOrWhiteSpace(name.Text);
        name.Enter += (_,_) => AcceptButton = create;
        entries.Enter += (_,_) => AcceptButton = open;
        create.Click += (_,_) => Open(true);
        open.Click += (_,_) => Open(false);
        Shown += (_,_) => Reload();
    }

    private void Reload()
    {
        try {
            entries.Items.Clear();
            entries.Items.AddRange(catalog.List(out var skipped).ToArray());
            note.Text = "每个环境只绑定一个 Claude 账号，初次打开需要单独设置。旧环境不会迁入。切换前请保存工作并停止上一个独立环境。"
                + (skipped == 0 ? "" : $"\n有 {skipped} 个环境记录异常，已保留原目录。");
            if (entries.Items.Count == 0) name.Focus();
        }
        catch (Exception error) { note.Text = error.Message; }
    }

    private void Open(bool newEnvironment)
    {
        try {
            var selection = newEnvironment ? catalog.Create(name.Text) : entries.SelectedItem as AccountEnvironment;
            if (selection == null) return;
            using var process = Process.Start(catalog.Launch(selection, Environment.ProcessPath!))
                ?? throw new IOException("无法启动独立环境，请重试。");
            DialogResult = DialogResult.OK;
        }
        catch (Exception error) { Reload(); MessageBox.Show(this, error.Message, Text); }
    }
}
