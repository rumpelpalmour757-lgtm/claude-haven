# Bundled by seal.py. Only an explicitly selected account guard needs
# elevation in the installed application. The boot monitor runs as nobody.
use strict;
use warnings;
use Cwd qw(abs_path);
use Digest::SHA;
use Fcntl qw(:DEFAULT :mode);
use File::Path qw(remove_tree);

my ($action, $source) = @ARGV;
my $label = 'org.claudehaven.machine-watch';
my $proof = "$label v1 __APP_DIGEST__\n";
my $job = "/Library/LaunchDaemons/$label.plist";
my $app = '/Applications/Claude Haven.app';
my $exe = "$app/Contents/MacOS/Claude Haven";
my $data = '/Library/Application Support/Claude Haven';
my $receipt = "$data/installed.sha256";
my $state = "$data/state";
my $status = "$state/status.json";
my $guard = '/Library/ClaudeHavenAccountGuard';
my $marker = "$guard/desktop.install";
my $ctl = '/bin/launchctl';
my $nobody = getpwnam('nobody');
my $plist = <<XML;
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>Program</key><string>$exe</string>
<key>ProgramArguments</key><array><string>$exe</string><string>--monitor</string></array>
<key>UserName</key><string>nobody</string>
<key>GroupName</key><string>nobody</string>
<key>WorkingDirectory</key><string>/</string>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>15</integer>
<key>Umask</key><integer>18</integer>
</dict></plist>
XML

sub require_ok { die "$_[1]\n" unless $_[0] }
sub exists_at { return scalar lstat($_[0]) || !$!{ENOENT} }

# Never invoke a shell, an executable in the source, or the status file.
sub capture {
    my $pid = open my $out, '-|';
    die "系统工具无法启动。\n" unless defined $pid;
    if (!$pid) {
        open STDERR, '>&', STDOUT or exit 1;
        exec { $_[0] } @_;
        exit 1;
    }
    local $/;
    my $text = <$out> // '';
    close $out;
    return ($?, $text);
}
sub run {
    my ($rc, $text) = capture(@_);
    my ($tool) = $_[0] =~ m{/([a-z]+)$};
    require_ok(!$rc, "系统工具 $tool 执行失败，请查看安装说明。");
    chomp $text;
    return $text;
}
sub entries {
    opendir my $dir, $_[0] or die "目录不可读。\n";
    my @names = sort grep { $_ ne '.' && $_ ne '..' } readdir $dir;
    closedir $dir;
    return @names;
}
sub safe_dir {
    my ($p, $owner, $admin) = @_;
    my @s = lstat $p;
    require_ok(@s && S_ISDIR($s[2]) && $s[4] == $owner && !($s[2] & 0002)
        && (!($s[2] & 0020) || ($admin && ($s[5] == 80 || $s[5] == 0))), "目录权限异常，已停止。");
}
sub exact_file {
    my ($p, $expected) = @_;
    sysopen my $f, $p, O_RDONLY | O_NOFOLLOW | O_NONBLOCK or return 0;
    my @s = stat $f;
    my $buf;
    return @s && S_ISREG($s[2]) && $s[3] == 1 && !$s[4] && !($s[2] & 0022)
        && read($f, $buf, 1 + length $expected) && $buf eq $expected;
}
sub write_new {
    my ($p, $contents) = @_;
    sysopen my $f, $p, O_WRONLY | O_EXCL | O_CREAT, 0644 or die "已有文件或无法写入。\n";
    unless (print($f $contents) && close($f) && exact_file($p, $contents)) {
        unlink $p;
        die "写入核对失败。\n";
    }
}

# No external or dangling links, devices, hard-linked files or privileged modes.
# PyInstaller links Frameworks and Resources using relative symlinks.
sub walk {
    my ($base, $rel, $mode, $sum) = @_;
    my $path = length($rel) ? "$base/$rel" : $base;
    my @s = lstat $path;
    require_ok(@s && $rel !~ /[\x00-\x1f]/, "应用目录有异常条目。");
    my $kind = $s[2];
    $sum->add($rel, "\0");
    if (S_ISLNK($kind)) {
        my $to = readlink $path;
        my $dst = abs_path($path);
        require_ok(defined($to) && $to !~ m{^/|[\x00-\x1f]} && defined($dst)
                   && index($dst, "$base/") == 0 && -e $path, "应用含外部链接或损坏链接。");
        my @parts = split m{/}, $rel;
        pop @parts;
        for (split m{/}, $to) {
            next if $_ eq '.' || $_ eq '';
            if ($_ eq '..') {
                require_ok(scalar(@parts), "应用链接越出目录。");
                pop @parts;
            } else {
                push @parts, $_;
            }
        }
        $sum->add("link\0", $to, "\0");
        return;
    }
    my $dir = S_ISDIR($kind);
    require_ok(($dir || (S_ISREG($kind) && $s[3] == 1)) && !($kind & 06000), "应用文件类型或权限不符。");
    my $perm = ($dir || ($kind & 0111)) ? 0755 : 0644;
    if ($mode eq 'stage') {
        require_ok(chown(0, 0, $path) && chmod($perm, $path), "应用权限无法设置。");
    } elsif ($mode eq 'installed') {
        require_ok(!$s[4] && ($kind & 07777) == $perm, "已安装应用的权限发生变化。");
    }
    if ($dir) {
        $sum->add("dir\0");
        for (entries($path)) {
            walk($base, length($rel) ? "$rel/$_" : $_, $mode, $sum);
        }
    } else {
        sysopen my $file, $path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK or die "应用文件不可读。\n";
        $sum->add("file:$perm:$s[7]\0")->addfile($file);
    }
}
sub manifest {
    my ($base, $mode) = @_;
    my $sum = Digest::SHA->new(256);
    require_ok(-d $base && !-l $base && abs_path($base) eq $base, "应用路径异常。");
    walk($base, '', $mode, $sum);
    return $sum->hexdigest;
}
sub validate_bundle {
    my ($base) = @_;
    my $info = "$base/Contents/Info.plist";
    my $main = "$base/Contents/MacOS/Claude Haven";
    require_ok(-f $main && -x $main && !-l $main && !-l $info, "启动文件无效。");
    my %fields = (CFBundleExecutable => 'Claude Haven', CFBundleIdentifier => 'org.claudehaven.desktop',
                  CFBundlePackageType => 'APPL');
    for my $key (keys %fields) {
        require_ok(run('/usr/bin/plutil', '-extract', $key, 'raw', '-o', '-', $info) eq $fields{$key},
                   "安装包的程序标识不符。");
    }
    run('/usr/bin/codesign', '--verify', '--deep', '--strict', '--all-architectures', $base);
    for my $p ($base, $main) {
        if (run('/usr/bin/xattr', $p) =~ /^com\.apple\.quarantine$/m) {
            my ($rc) = capture('/usr/sbin/spctl', '--assess', '--type', 'execute', $base);
            require_ok(!$rc, "系统未认可此下载应用。请使用通过 Apple 认证的版本。");
            last;
        }
    }
}

sub loaded {
    my ($code, $text) = capture($ctl, 'print', "system/$label");
    return '' if $code && $text =~ /Could not find service/;
    require_ok(!$code && $text =~ /^\s*path = \Q$job\E\s*$/m && $text =~ /^\s*program = \Q$exe\E\s*$/m
               && $text =~ /^\s*arguments = \{\s*\Q$exe\E\s+--monitor\s*\}/m
               && $text !~ /^\s*username = (?!nobody\s*$)/m,
               "无法确认后台任务归属。");
    return $text;
}
sub own_status {
    my ($ready) = @_;
    my @s = lstat $status;
    return @s && S_ISREG($s[2]) && $s[3] == 1 && $s[4] == $nobody && !($s[2] & 0022)
        && (!$ready || ($s[7] && ($s[2] & 0004)));
}
sub ready {
    my $text = loaded();
    return 0 unless $text =~ /^\s*state = running$/m && $text =~ /^\s*pid = (\d+)$/m;
    my ($rc, $uid) = capture('/bin/ps', '-o', 'uid=', '-p', $1);
    return 0 unless !$rc && $uid =~ /^\s*(-?\d+)\s*$/ && ($1 & 0xffffffff) == ($nobody & 0xffffffff);
    return own_status(1);
}

sub stop_owned {
    return unless loaded();
    require_ok(exact_file($job, $plist), "后台任务已改变。");
    run($ctl, 'bootout', "system/$label");
    for (1..5) {
        return unless loaded();
        sleep 1;
    }
    require_ok(!loaded(), "后台任务未完全停止。");
}
sub remove_data {
    if (exists_at($state)) {
        safe_dir($state, $nobody, 0);
        if (exists_at($status)) {
            require_ok(own_status() && unlink($status), "无法确认状态文件。");
        }
        rmdir $state or die "状态目录有其他文件，已保留。\n";
    }
}
sub matches_release {
    return "$label v1 " . manifest(@_) . "\n" eq $proof;
}
sub check_installed {
    safe_dir($data, 0, 0);
    safe_dir($state, $nobody, 0);
    require_ok(exact_file($job, $plist) && exact_file($receipt, $proof) && matches_release($app, 'installed'),
               "任务或应用与安装记录不一致。请用安装该版本时的原包。");
}
sub guard_installed {
    return 0 unless exists_at($guard);
    safe_dir($guard, 0, 0);
    return 0 unless exists_at($marker);
    require_ok(exact_file($marker, 'desktop-v1'), "已有其他专用防护，未修改。");
    return 1;
}
sub setup_guard {
    check_installed();
    require_ok(!exists_at($guard), "已有专用防护目录，未覆盖。");
    my @account = getpwnam('havenprotected');
    require_ok(@account && $account[0] eq 'havenprotected' && $account[6] eq 'Claude Haven dedicated account'
               && $account[2] >= 501 && $account[2] < 60000, "专用账户不存在或同名账户不符，未修改。");
    validate_bundle($app);
    print "正在打开专用防护向导。请核对本机代理端口并确认是否安装。\n";
    my ($rc) = capture($exe, '--guard-install');
    if ($rc == (2 << 8) && !exists_at($guard)) {
        print "已取消专用防护。普通模式仍可使用。\n";
        return;
    }
    require_ok(!$rc, "专用防护配置失败。如未看到向导，请在本机管理员桌面双击 SetupGuard.command 重试。");
    require_ok(guard_installed(), "无法确认专用防护已安装。请先检查安装状态，暂勿启动专用客户端。");
    print "已配置专用防护。请保存工作并自行重启 Mac 使其生效。\n";
}
sub install {
    require_ok(!grep({ exists_at($_) } ($app, $job, $data)) && !loaded(),
               "已有同名应用、状态目录或后台任务，未覆盖。");
    require_ok(matches_release($source, 'source'), "安装包与此版本不匹配。");
    validate_bundle($source);
    my ($published, $registered, $recorded, $staged);
    mkdir $data, 0700 or die "无法建立安装目录。\n";
    eval {
        $staged = "$data/Claude Haven.app";
        run('/usr/bin/ditto', '--rsrc', '--extattr', '--qtn', '--noacl', $source, $staged);
        require_ok(matches_release($staged, 'stage'), "拷贝内容不一致。");
        validate_bundle($staged);
        write_new($receipt, $proof);
        $recorded = 1;
        require_ok(!exists_at($app) && rename($staged, $app), "应用不能放入应用程序目录。");
        $published = 1;
        require_ok(mkdir($state, 0755), "状态目录无法创建。");
        unless (chown($nobody, 0, $state)) {
            rmdir $state;
            die "状态目录所有者无法设置。\n";
        }
        require_ok(chmod(0755, $data), "状态目录权限无法设置。");
        write_new($job, $plist);
        $registered = 1;
        run($ctl, 'bootstrap', 'system', $job);
        my $deadline = time + 40;
        while (!ready()) {
            die "后台进程未能写入可读状态。\n" if time >= $deadline;
            sleep 1;
        }
        1;
    } or do {
        my $reason = $@;
        eval {
            if ($registered) {
                stop_owned();
                require_ok(exact_file($job, $plist) && unlink($job), "任务文件已改变。");
            }
            remove_data();
            if ($published) {
                require_ok(matches_release($app, 'installed') && rename($app, $staged), "应用已改变。");
            }
            remove_tree($staged) if exists_at($staged);
            unlink $receipt if $recorded && exact_file($receipt, $proof);
            rmdir $data or die "安装目录已改变。\n";
            1;
        } or die "安装失败，回退遇到异常，已保留待核实文件。\n";
        die $reason;
    };
}
sub uninstall {
    if (!grep({ exists_at($_) } ($app, $job, $data)) && !loaded()) {
        return;
    }
    check_installed();
    loaded();  # Refuse a conflicting live job before changing the optional guard.
    require_ok(join("\n", entries($data)) eq "installed.sha256\nstate" &&
               !grep({ $_ ne 'status.json' } entries($state)) && (!exists_at($status) || own_status()),
               "状态目录中有未知文件，未删除。");
    if (guard_installed()) {
        validate_bundle($app);
        my ($rc) = capture($exe, '--guard-remove');
        require_ok(!$rc && !guard_installed(), "专用防护未能移除，已保留应用。");
        print "已移除桌面版专用防护。请保存工作并自行重启 Mac 使其生效。\n";
    }
    stop_owned();
    remove_data();
    unlink $job or die "无法移除本软件任务。\n";
    remove_tree($app);
    require_ok(!exists_at($app) && unlink($receipt) && rmdir($data), "未能完整移除，未知文件已保留。");
}

eval {
    if ($action eq 'seal' && $^O eq 'darwin' && $>) {
        my $digest = manifest($source, 'source');
        validate_bundle($source);
        print "$digest\n";
        exit 0;
    }
    require_ok($^O eq 'darwin' && !$> && defined($nobody) && $nobody, "仅支持 macOS 管理员安装。");
    umask 0022;
    for ('/Applications', '/Library', '/Library/Application Support', '/Library/LaunchDaemons') {
        safe_dir($_, 0, 1);
    }
    if ($action eq 'install') { install() }
    elsif ($action eq 'setup') { setup_guard() }
    elsif ($action eq 'uninstall') { uninstall() }
    else { die "操作不明确。\n" }
    1;
} or do {
    my $message = $@;
    print STDERR ($message =~ /^[^\x00-\x7f][^\n]*\n$/ ? $message : "操作失败。请检查安装包和系统权限。\n");
    exit 1;
};
