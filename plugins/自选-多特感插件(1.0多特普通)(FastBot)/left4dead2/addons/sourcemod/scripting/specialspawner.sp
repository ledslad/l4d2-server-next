#pragma semicolon 1
#pragma newdecls required

#include <sourcemod>
#include <left4dhooks>

#define PLUGIN_VERSION "1.5.2-vanilla-quantity-flow"
#define SI_CLASS_COUNT 6
#define SPAWN_IN_FRONT_OF_SURVIVORS 7

static const char g_sClassLimitNames[SI_CLASS_COUNT][] =
{
    "z_smoker_limit",
    "z_boomer_limit",
    "z_hunter_limit",
    "z_spitter_limit",
    "z_jockey_limit",
    "z_charger_limit"
};

ConVar g_cvBaseLimit;
ConVar g_cvExtraLimit;
ConVar g_cvExtraSize;
ConVar g_cvRushDistance;
ConVar g_cvMaxPlayerZombies;
ConVar g_cvMinionLimit;
ConVar g_cvSurvivalMaxSpecials;
ConVar g_cvClassLimits[SI_CLASS_COUNT];

int g_iSpecialLimit = 4;
int g_iClassLimits[SI_CLASS_COUNT];
bool g_bRushPenalty;
bool g_bMapActive;
int g_iSurvivorCount = -1;
Handle g_hRecalcTimer;
Handle g_hPollTimer;

public Plugin myinfo =
{
    name = "Special Spawner",
    author = "Tordecybombo, breezy, FastBot",
    description = "Keeps vanilla Director behavior and only scales the special infected count by survivor groups",
    version = PLUGIN_VERSION,
};

public void OnPluginStart()
{
    g_cvBaseLimit = CreateConVar("ss_base_limit", "4", "4人以内的特感总数", FCVAR_NOTIFY, true, 1.0, true, 32.0);
    g_cvExtraLimit = CreateConVar("ss_extra_limit", "1", "每组额外幸存者增加的特感数量", FCVAR_NOTIFY, true, 0.0, true, 32.0);
    g_cvExtraSize = CreateConVar("ss_extra_size", "2", "每增加多少名幸存者算一组", FCVAR_NOTIFY, true, 1.0, true, 32.0);
    g_cvRushDistance = CreateConVar("ss_rush_distance", "2000.0", "前后存活生还者 Flow 差达到此距离时，轻度偏向在队伍前方生成特感；0=关闭", FCVAR_NOTIFY, true, 0.0);

    g_cvMaxPlayerZombies = FindConVar("z_max_player_zombies");
    g_cvMinionLimit = FindConVar("z_minion_limit");
    g_cvSurvivalMaxSpecials = FindConVar("survival_max_specials");
    for (int i = 0; i < SI_CLASS_COUNT; i++)
    {
        g_cvClassLimits[i] = FindConVar(g_sClassLimitNames[i]);
        if (g_cvClassLimits[i] != null)
            g_cvClassLimits[i].AddChangeHook(CvarChanged);
    }

    g_cvBaseLimit.AddChangeHook(CvarChanged);
    g_cvExtraLimit.AddChangeHook(CvarChanged);
    g_cvExtraSize.AddChangeHook(CvarChanged);
    g_cvRushDistance.AddChangeHook(CvarChanged);

    HookEvent("round_start", Event_Recalculate, EventHookMode_PostNoCopy);
    HookEvent("round_end", Event_Recalculate, EventHookMode_PostNoCopy);
    HookEvent("player_team", Event_PlayerTeam, EventHookMode_Post);
    HookEvent("player_spawn", Event_Recalculate, EventHookMode_Post);
    HookEvent("player_death", Event_SpecialDeath, EventHookMode_Post);
    RegAdminCmd("sm_ssstatus", Command_Status, ADMFLAG_CONFIG, "Inspect survivor tiers and living special infected counts");

    AutoExecConfig(true, "specialspawner");
    g_bMapActive = true;
    StartPollTimer();
    RecalculateSpecialLimit();
}

public void OnPluginEnd()
{
    g_bMapActive = false;
    delete g_hRecalcTimer;
    delete g_hPollTimer;
}

public void OnMapStart()
{
    g_bMapActive = true;
    g_iSurvivorCount = -1;
    StartPollTimer();
    RecalculateSpecialLimit();
}

public void OnMapEnd()
{
    g_bMapActive = false;
    // These are owned timers, without NO_MAPCHANGE automatic destruction.
    // Delete also clears the variables before disconnect events can reschedule.
    delete g_hRecalcTimer;
    delete g_hPollTimer;
}

public void OnConfigsExecuted()
{
    if (g_bMapActive)
        RecalculateSpecialLimit();
}

void StartPollTimer()
{
    if (g_hPollTimer == null)
        g_hPollTimer = CreateTimer(1.0, Timer_Poll, _, TIMER_REPEAT);
}

public void OnClientDisconnect(int client)
{
    ScheduleRecalculate();
}

public void Event_Recalculate(Event event, const char[] name, bool dontBroadcast)
{
    if (StrEqual(name, "player_spawn"))
        AuditSpecial("spawn", GetClientOfUserId(event.GetInt("userid")));
    ScheduleRecalculate();
}

public void Event_SpecialDeath(Event event, const char[] name, bool dontBroadcast)
{
    AuditSpecial("death", GetClientOfUserId(event.GetInt("userid")));
}

public void Event_PlayerTeam(Event event, const char[] name, bool dontBroadcast)
{
    ScheduleRecalculate();
}

public void CvarChanged(ConVar convar, const char[] oldValue, const char[] newValue)
{
    ScheduleRecalculate();
}

void ScheduleRecalculate()
{
    if (!g_bMapActive)
        return;
    delete g_hRecalcTimer;
    g_hRecalcTimer = CreateTimer(0.2, Timer_Recalculate);
}

Action Timer_Recalculate(Handle timer)
{
    g_hRecalcTimer = null;
    RecalculateSpecialLimit();
    return Plugin_Stop;
}

Action Timer_Poll(Handle timer)
{
    RecalculateSpecialLimit();
    return Plugin_Continue;
}

void RecalculateSpecialLimit()
{
    int survivors;
    for (int i = 1; i <= MaxClients; i++)
    {
        if (IsClientInGame(i) && GetClientTeam(i) == 2)
            survivors++;
    }

    UpdateRushPenalty();

    int limit = SpecialLimitForSurvivors(survivors, g_cvBaseLimit.IntValue, g_cvExtraLimit.IntValue, g_cvExtraSize.IntValue);
    limit = ClampInt(limit, 1, MaxClients);

    bool changed = survivors != g_iSurvivorCount || limit != g_iSpecialLimit;
    g_iSurvivorCount = survivors;
    g_iSpecialLimit = limit;

    // These are capacity gates only. The Director still controls classes,
    // targets, spawn timing and positions through its normal game logic.
    if (g_cvMaxPlayerZombies != null)
    {
        g_cvMaxPlayerZombies.SetBounds(ConVarBound_Upper, true, float(MaxClients));
        g_cvMaxPlayerZombies.IntValue = limit;
    }
    if (g_cvMinionLimit != null)
        g_cvMinionLimit.IntValue = limit;
    if (g_cvSurvivalMaxSpecials != null)
        g_cvSurvivalMaxSpecials.IntValue = limit;

    // Native class limits belong to the server configuration. Polling and
    // survivor tier changes must never overwrite an administrator's choices.
    int classLimits[SI_CLASS_COUNT];
    ReadClassLimits(classLimits);
    for (int i = 0; i < SI_CLASS_COUNT; i++)
    {
        if (g_iClassLimits[i] != classLimits[i])
            changed = true;
        g_iClassLimits[i] = classLimits[i];
    }
    if (changed)
        AuditCapacity(survivors, limit, classLimits);
}

void ReadClassLimits(int limits[SI_CLASS_COUNT])
{
    for (int i = 0; i < SI_CLASS_COUNT; i++)
        limits[i] = g_cvClassLimits[i] != null ? g_cvClassLimits[i].IntValue : 0;
}

int SpecialLimitForSurvivors(int survivors, int baseLimit, int extraLimit, int extraSize)
{
    int extraGroups = survivors > 4 ? (survivors - 4 + extraSize - 1) / extraSize : 0;
    return baseLimit + extraGroups * extraLimit;
}

void AuditCapacity(int survivors, int limit, const int classLimits[SI_CLASS_COUNT])
{
    char path[PLATFORM_MAX_PATH], day[16], map[128];
    FormatTime(day, sizeof(day), "%Y%m%d");
    GetCurrentMap(map, sizeof(map));
    BuildPath(Path_SM, path, sizeof(path), "logs/specialspawner_%s.log", day);
    LogToFileEx(path, "epoch=%d tick=%d version=" ... PLUGIN_VERSION ... " event=capacity map=%s survivors=%d target=%d limits=%d,%d,%d,%d,%d,%d",
        GetTime(), GetGameTickCount(), map, survivors, limit,
        classLimits[0], classLimits[1], classLimits[2], classLimits[3], classLimits[4], classLimits[5]);
}

int CountSpecials(int counts[SI_CLASS_COUNT])
{
    int total;
    for (int i = 1; i <= MaxClients; i++)
    {
        if (!IsClientInGame(i) || GetClientTeam(i) != 3 || !IsPlayerAlive(i) || GetEntProp(i, Prop_Send, "m_isGhost"))
            continue;
        int type = GetEntProp(i, Prop_Send, "m_zombieClass");
        if (type >= 1 && type <= SI_CLASS_COUNT)
        {
            counts[type - 1]++;
            total++;
        }
    }
    return total;
}

void AuditSpecial(const char[] event, int client)
{
    if (client < 1 || !IsClientInGame(client) || GetClientTeam(client) != 3)
        return;
    int type = GetEntProp(client, Prop_Send, "m_zombieClass");
    if (type < 1 || type > SI_CLASS_COUNT)
        return;
    int counts[SI_CLASS_COUNT];
    int alive = CountSpecials(counts);
    int classLimits[SI_CLASS_COUNT];
    ReadClassLimits(classLimits);
    char path[PLATFORM_MAX_PATH], day[16], map[128];
    FormatTime(day, sizeof(day), "%Y%m%d");
    GetCurrentMap(map, sizeof(map));
    BuildPath(Path_SM, path, sizeof(path), "logs/specialspawner_%s.log", day);
    LogToFileEx(path, "epoch=%d tick=%d event=%s map=%s uid=%d class=%d survivors=%d target=%d alive=%d classes=%d,%d,%d,%d,%d,%d duplicate=%d over_class=%d over_target=%d",
        GetTime(), GetGameTickCount(), event, map, GetClientUserId(client), type, g_iSurvivorCount, g_iSpecialLimit,
        alive, counts[0], counts[1], counts[2], counts[3], counts[4], counts[5], counts[type - 1] > 1,
        counts[type - 1] > classLimits[type - 1], alive > g_iSpecialLimit);
}

public Action Command_Status(int client, int args)
{
    int humans, bots;
    for (int i = 1; i <= MaxClients; i++)
        if (IsClientInGame(i) && GetClientTeam(i) == 2)
        {
            if (IsFakeClient(i)) bots++;
            else humans++;
        }
    int counts[SI_CLASS_COUNT];
    int alive = CountSpecials(counts);
    int classLimits[SI_CLASS_COUNT];
    ReadClassLimits(classLimits);
    ReplyToCommand(client, "[ss] v" ... PLUGIN_VERSION ... " survivors=%d humans=%d bots=%d target=%d alive=%d classes=%d,%d,%d,%d,%d,%d limits=%d,%d,%d,%d,%d,%d poll=%d rush=%d",
        humans + bots, humans, bots, g_iSpecialLimit, alive, counts[0], counts[1], counts[2], counts[3], counts[4], counts[5],
        classLimits[0], classLimits[1], classLimits[2], classLimits[3], classLimits[4], classLimits[5], g_hPollTimer != null, g_bRushPenalty);
    return Plugin_Handled;
}

void UpdateRushPenalty()
{
    float furthest;
    float nearest;
    bool found;

    for (int i = 1; i <= MaxClients; i++)
    {
        if (!IsClientInGame(i) || GetClientTeam(i) != 2 || !IsPlayerAlive(i) || GetEntProp(i, Prop_Send, "m_isIncapacitated"))
            continue;

        float flow = L4D2Direct_GetFlowDistance(i);
        if (flow <= 0.0 || flow == -9999.0)
            continue;

        if (!found)
        {
            furthest = flow;
            nearest = flow;
            found = true;
        }
        else
        {
            if (flow > furthest)
                furthest = flow;
            if (flow < nearest)
                nearest = flow;
        }
    }

    float threshold = g_cvRushDistance.FloatValue;
    g_bRushPenalty = threshold > 0.0 && found && furthest - nearest >= threshold;
}

int ClampInt(int value, int minValue, int maxValue)
{
    if (value < minValue)
        return minValue;
    if (value > maxValue)
        return maxValue;
    return value;
}

public Action L4D_OnGetScriptValueInt(const char[] key, int &retVal)
{
    if (StrEqual(key, "PreferredSpecialDirection", false) && g_bRushPenalty)
    {
        // Keep Director timing, classes and spawn safety checks. Only provide
        // a mild front-of-team preference while the active survivors are spread out.
        retVal = SPAWN_IN_FRONT_OF_SURVIVORS;
        return Plugin_Handled;
    }

    if (StrEqual(key, "MaxSpecials", false) || StrEqual(key, "cm_MaxSpecials", false))
    {
        retVal = g_iSpecialLimit;
        return Plugin_Handled;
    }
    return Plugin_Continue;
}
