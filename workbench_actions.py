"""Small UI-facing results. No raw inventories or failure details leave a worker."""
from datetime import datetime
from pathlib import Path

import claude_local_data
import config_snapshot
import exit_check
import machine_inventory
import machine_network
from tun_observe import TAIPEI


def advice(row):
    if row.get('cage') or row.get('legacy'):
        return '保留已有环境', '检测到独立环境或原有守护。继续用当前分流，网络卡住时可开启断流观察。'
    if not row.get('known'):
        return '部分状态待核对', '已保留能读取的结果。权限不足或读数不全时，配置向导会重新核对。'
    if row.get('network_state') == 'Running':
        return '整机任务运行中', '任务运行和实际可用性分开判断。请查看下方路由状态，需要时单独检查出口。'
    if row.get('conflict'):
        return '请先核实网络归属', '检测到其他任务、多个客户端或路由不完整。保留现有设置，避免重复接管。'
    if row.get('tun_count'):
        return '继续使用已有隧道', '识别到活动接口和路由。网页持续加载时，可在断流观察中检查收发和连接积压。'
    return '尚未发现活动隧道', '如需整机分流，进入网络配置，使用已有本机代理或自己的 HTTPS CONNECT 线路。'


def dashboard():
    data = machine_inventory.inspect_machine()
    rows = machine_inventory.rows(data)
    rows['advice'] = advice(data)
    rows['profile'] = machine_network.profile_status()
    rows['updated'] = datetime.now(TAIPEI).strftime('%H:%M:%S')
    return rows


def check_path():
    level, title, text = exit_check.judge(exit_check.collect())
    return title + '。' + text


def snapshot(client, mode, source, destination):
    """Never replace an active configuration. Keep file paths out of UI results."""
    if client not in ('v2rayN', 'Claude Code') or mode not in ('backup', 'verify', 'recover'):
        raise ValueError
    if not source or (mode != 'verify' and not destination):
        raise ValueError
    proxy = client == 'v2rayN'
    if mode == 'verify':
        verify = config_snapshot.verify_snapshot if proxy else claude_local_data.verify
        verify(source)
        return '快照与清单一致。请仅使用自己创建并妥善保管的快照。'
    if mode == 'recover':
        recover = config_snapshot.recover_snapshot if proxy else claude_local_data.recover
        recover(source, destination)
        return '已经复核并提取到所选位置下的新目录。当前使用的文件保持原样。'
    if proxy:
        if Path(source).name.casefold() != 'guiconfigs':
            raise ValueError
        config_snapshot.create_snapshot(source, destination)
    else:
        claude_local_data.backup(source, None, destination, include_sessions=False)
    return '已在所选位置新建并验证快照。备份含私人配置，请勿上传或转发。'
