# 1.0 多特普通特感数量插件

本版本只调整 Director 的特感容量，并提供可关闭的轻度跑图压力。源码不手动调用 L4D2_SpawnSpecial、不强制蹲伏、不自动处死无目标特感；正常情况下生成时机、位置、目标选择、行动逻辑、血量和伤害均由原版控制。

## 数量规则

按生还者队伍总人数计算，真人和 Bot 都计入：

| 生还者人数 | 特感总容量目标 |
|---:|---:|
| 1～4 | 4 |
| 5～6 | 5 |
| 7～8 | 6 |
| 9～10 | 7 |

默认配置为 ss_base_limit=4、ss_extra_limit=1、ss_extra_size=2。插件每秒读取一次队伍人数，并在人数变化时立即更新容量；它不会创建自定义刷特计时器。

当前维护版 `1.5.2-vanilla-quantity-flow` 保留 1.5.1 的换图计时器修复，并取消每秒强制写入每类上限的行为。总容量随人数变化，每类同时存活上限独立读取原生 `z_*_limit` 配置；改配置后不会再被人数重算覆盖。

`sm_ssstatus` 显示真人、Bot、生还者总数、目标上限、当前存活特感总数、分类数量及各类配置上限。`classes` 和 `limits` 顺序均为 Smoker、Boomer、Hunter、Spitter、Jockey、Charger。`addons/sourcemod/logs/specialspawner_YYYYMMDD.log` 记录人数／容量／分类上限变化及特感生成、死亡，包含 epoch、tick、地图、userid、种类、各类存活数、同类共存与超目标标记。`duplicate=1` 仅表示同类超过一只；`over_class=1` 才表示超过该类配置上限。日志日期使用游戏进程时区；按 epoch 换算北京时间。幽灵、Tank 和 Witch 不计入这六类存活数量。

管理员主动刷怪不在这里强制拦截或删除；可将生成日志与 All4Dead 命令记录按时间关联。不能把管理员手动生成的特感直接归因为 Director 自然刷新。插件也不会为了符合人数下降后的新上限主动杀死已经存在的特感。

## 配置

配置文件为 left4dead2/cfg/sourcemod/specialspawner.cfg：

    ss_base_limit "4"
    ss_extra_limit "1"
    ss_extra_size "2"
    ss_rush_distance "2000.0"

    sm_cvar z_smoker_limit "1"
    sm_cvar z_boomer_limit "1"
    sm_cvar z_hunter_limit "1"
    sm_cvar z_spitter_limit "1"
    sm_cvar z_jockey_limit "1"
    sm_cvar z_charger_limit "1"

例如允许最多 2 牛和 2 舌头，直接将本配置文件中 `sm_cvar z_charger_limit` 和 `sm_cvar z_smoker_limit` 后的值改为 `"2"`，其余按需保留。保留 `sm_cvar` 前缀，以正确设置带 cheat 标志的原生变量。保存后执行 `exec sourcemod/specialspawner.cfg`，或在面板应用配置；只保存文件不会立即改变当前运行值。运行时也可用 `sm_cvar z_charger_limit 2` 临时调整，持久保存仍应写入配置文件。

六人时总容量仍为 5，因此允许 `2 牛 + 2 舌头 + 1 其他`，不保证每波按此组合生成。分类设置是上限，不是每波配额；`0` 禁用该类。插件不再根据总人数自动把每类改为 1 或 2。若所有分类上限之和小于人数总目标（例如各类都为 1 而总目标为 7），自然生成可能达不到总目标，需要按自己的需求提高部分分类上限。Director／地图脚本仍决定实际生成，管理员手动刷怪不受本插件强制拦截。

ss_extra_size 表示每增加多少名生还者增加一只特感，使用向上取整：超过 4 人后，5～6 人增加 1，7～8 人增加 2。

`ss_rush_distance` 按存活且未倒地的生还者计算最前与最后玩家的 Flow 差距。达到 2000 时只向 Director 提供一次“偏向队伍前方生成”的方向建议，不改变刷新计时、不增加数量、不手动刷特感；设为 `0` 可关闭。

## 验证和回滚

SourcePawn 1.12 编译应无警告。线上更新只需备份并热加载 specialspawner.smx，不需要重启游戏容器。回滚时恢复备份文件，然后执行 sm plugins reload specialspawner 和 exec sourcemod/specialspawner.cfg。

`verify-state.ps1` 直接执行人数重算和计时器生命周期回调，使用模拟引擎计时器和 ConVar 覆盖 1～10 人分档、6 人目标为 5、合并更新、地图结束后断线事件、跨 8 次换图重建轮询及卸载清理；并验证 2 牛／2 舌头经过多次轮询、人数变化、配置执行和换图后仍保留、分类 0 不被覆盖、总目标 7 不再自动提高分类上限。不在生产生成测试怪物。
