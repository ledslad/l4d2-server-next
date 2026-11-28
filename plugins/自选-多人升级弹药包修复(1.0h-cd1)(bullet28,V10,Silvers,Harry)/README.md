# 多人燃烧／高爆升级包修复

支持超过 4 名生还者领取燃烧弹药包和高爆弹药包，每位生还者对每个包限成功领取一次，等当前生还者全部领取后清理。默认不改变弹药量、伤害、部署速度或地图投放数量。

基于 [Harry 维护的 Upgrade Pack Fixes](https://github.com/fbef0102/L4D1_2-Plugins/tree/master/l4d_both_fixUpgradePack)，原作者 bullet28、V10、Silvers、Harry，原讨论 [AlliedModders](https://forums.alliedmods.net/showthread.php?t=322824)。原始源码及说明保存在 `upstream/`，本地维护版为 `1.0h-cd1`。

## 功能与修正

- 解除原版按角色记录及有限领取次数造成的多人领取限制，使用每玩家、每实体引用的成功领取记录；重复角色也能各领一次。
- 原生发弹成功后才记账，不把无法升级的尝试算成已领取；最后一人的原生发弹完成后，延后一帧判断全员领取并删除正确的实体索引。
- 真人／Bot 接管合并并转移领取记录，已领取的角色不能靠接管同一 Bot 重复领取；相同角色模型的未领取队友仍保留资格。
- 热加载时接管地图中已有的两类升级弹药包，新生成的包自动处理。已经部分使用的旧包缺少原始每玩家记录，加载后会开始本插件的每玩家记录，不能还原之前由哪个重复角色领取过；新包没有这一限制。
- 地图结束、包销毁、实体索引复用和卸载时清理计时器及记录；可选超时计时器默认关闭。死亡但仍在生还者队伍中的玩家保留资格，因此可能等其复活后领取才清理；全员离开时不主动删除剩余包。

## 配置

`cfg/sourcemod/l4d_both_fixUpgradePack.cfg`：

```cfg
l4d_both_fixUpgradePack_denied_sound "1"
l4d_both_fixUpgradePack_incendiary_multi "1.0"
l4d_both_fixUpgradePack_explosive_multi "1.0"
l4d_both_fixUpgradePack_clear_time "0"
```

`clear_time=0` 关闭首次成功领取后的超时清理，等全员领取；正数为超时秒数。两个 `multi` 是领取弹药数量倍率，不是伤害倍率，默认 1。不与 `l4d2_upgradepackfix.smx` 或 `l4d2_upgrade_block.smx` 同时启用。

需要 SourceMod、SDKTools、SDKHooks，以及随包提供且适配当前游戏版本的 `gamedata/l4d_both_fixUpgradePack.txt`。Linux 内部计数字段当前为 5196，必须在游戏更新后重新核对，不能沿用未知偏移写内存。源码缺少 gamedata 或遇到异常计数会明确加载失败。

管理员命令 `sm_upgradepack_status` 显示版本、内部偏移、人数、已挂接的包数、计时器数及三项主要配置。正常成功领取会记录 `upgrade_pickup`，含 entity/ref/userid/type/successful_uses，便于核对第五、第六次领取。

## 验证与卸载

SourcePawn 1.12 编译无警告。运行 `verify-pickups.ps1` 可直接执行实际回调源码，在模拟原生发弹和计时器环境中验证多人领取、角色重复、领取失败／重复、接管、最后领取后清理、索引复用及地图／卸载清理。模拟检查不等同于生产六人实战验收。

卸载时先卸载插件，恢复已挂接包的有限原生计数，再移走本插件 SP/SMX/gamedata/CFG。之后原版多人领取限制会恢复。只移动 SMX 而不卸载不会结束当前运行的插件。
