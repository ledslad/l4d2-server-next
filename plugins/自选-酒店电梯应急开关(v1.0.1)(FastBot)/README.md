# 酒店电梯应急开关 1.0.1

适用于《求生之路 2》原版死亡中心第一关 `c1m1_hotel`。开局给原版开门逻辑留出 8 秒。如果轿厢停在楼上，两扇入口门停止移动且至少一扇未全开，走廊墙边会出现应急开关。生还者对准开关按 **E**，补发楼上两扇门的 `Open`。门恢复后开关收起，玩家进轿厢后继续使用原有按钮。

开关位置和实体布局参考 ZoneMod。插件沿用原地图的开门和下行流程，并按 Hammer ID 区分楼上门和楼下同名门。检测到原版下行流程启动或轿厢离开上层时，开关收起。已经使用 ZoneMod 外部呼叫按钮的地图也不会出现第二套开关。[ZoneMod 配置](https://github.com/SirPlease/L4D2-Competitive-Rework/blob/HEAD/cfg/stripper/zonemod/maps/c1m1_hotel.cfg#L805)

通过 Manager 导入并启用 ZIP，或将 `left4dead2/` 中的文件合并到服务器游戏目录并加载 `l4d2_hotel_elevator_backup.smx`。依赖 SourceMod 和 SDKTools。管理员可运行 `sm_hotel_elevator_status` 检查地图、门和开关状态。回滚通过禁用并卸载本插件。卸载会移除应急开关。

SourcePawn 1.12.0.7260 编译通过。已读取原版 BSP 验证实体 ID、门的行程和按钮刷体位置。1.0.1 修正服务器为出发 relay 返回实体引用时的运行错误。游戏内按键效果待验收。
