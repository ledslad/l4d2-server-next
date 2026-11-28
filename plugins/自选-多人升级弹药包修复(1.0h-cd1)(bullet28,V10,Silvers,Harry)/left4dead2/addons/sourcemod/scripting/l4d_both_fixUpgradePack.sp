#pragma semicolon 1
#pragma newdecls required
#include <sourcemod>
#include <sdktools>
#include <sdkhooks>

#define PLUGIN_VERSION "1.0h-cd1"
#define MAXENTITIES 2048
#define USE_CAPACITY 127
#define DENY_SOUND "buttons/button11.wav"

public Plugin myinfo =
{
    name = "Upgrade Pack Fixes",
    author = "bullet28, V10, Silvers, Harry; FastBot",
    description = "Per-survivor upgrade packs for multiplayer, with cleanup after successful pickup",
    version = PLUGIN_VERSION,
    url = "https://github.com/fbef0102/L4D1_2-Plugins/tree/master/l4d_both_fixUpgradePack"
};

ConVar g_cvDeniedSound, g_cvIncendiaryMulti, g_cvExplosiveMulti, g_cvClearTime;
int g_iUseCountOffset;
ArrayList g_aUsedUpgrades[MAXPLAYERS + 1];
float g_fLastDenySound[MAXPLAYERS + 1];
int g_iPackRef[MAXENTITIES + 1];
int g_iPendingUserId[MAXENTITIES + 1];
int g_iInitialCount[MAXENTITIES + 1];
int g_iSuccessfulUses[MAXENTITIES + 1];
bool g_bExplosive[MAXENTITIES + 1];
Handle g_hDeleteTimer[MAXENTITIES + 1];

public APLRes AskPluginLoad2(Handle myself, bool late, char[] error, int errMax)
{
    if (GetEngineVersion() != Engine_Left4Dead2)
    {
        strcopy(error, errMax, "This plugin requires Left 4 Dead 2");
        return APLRes_SilentFailure;
    }
    return APLRes_Success;
}

public void OnPluginStart()
{
    GameData data = new GameData("l4d_both_fixUpgradePack");
    if (data == null)
        SetFailState("Missing gamedata/l4d_both_fixUpgradePack.txt");
    g_iUseCountOffset = data.GetOffset("m_iUpgradePackCanUseCount");
    delete data;
    if (g_iUseCountOffset <= 0)
        SetFailState("Missing m_iUpgradePackCanUseCount offset");

    g_cvDeniedSound = CreateConVar("l4d_both_fixUpgradePack_denied_sound", "1", "Play a sound for a duplicate pickup", FCVAR_NOTIFY, true, 0.0, true, 1.0);
    g_cvIncendiaryMulti = CreateConVar("l4d_both_fixUpgradePack_incendiary_multi", "1.0", "Incendiary ammo amount multiplier", FCVAR_NOTIFY, true, 1.0);
    g_cvExplosiveMulti = CreateConVar("l4d_both_fixUpgradePack_explosive_multi", "1.0", "Explosive ammo amount multiplier", FCVAR_NOTIFY, true, 1.0);
    g_cvClearTime = CreateConVar("l4d_both_fixUpgradePack_clear_time", "0", "Seconds after first successful pickup to remove the pack, zero waits for all survivors", FCVAR_NOTIFY, true, 0.0);
    AutoExecConfig(true, "l4d_both_fixUpgradePack");

    for (int i = 0; i <= MAXENTITIES; i++)
        g_iPackRef[i] = INVALID_ENT_REFERENCE;
    ResetAllUsedUpgrades();
    HookEvent("round_start", EventRoundStart);
    HookEvent("player_bot_replace", OnBotSwap);
    HookEvent("bot_player_replace", OnBotSwap);
    RegAdminCmd("sm_upgradepack_status", CommandStatus, ADMFLAG_CONFIG, "Show upgrade pack settings and pickup counts");
    if (IsServerProcessing())
        PrecacheSound(DENY_SOUND, true);
    HookExistingPacks();
}

public void OnAllPluginsLoaded()
{
    if (FindPluginByFile("l4d2_upgradepackfix.smx") != null || FindPluginByFile("l4d2_upgrade_block.smx") != null)
        SetFailState("Remove l4d2_upgradepackfix.smx and l4d2_upgrade_block.smx before enabling this plugin");
}

public void OnMapStart()
{
    PrecacheSound(DENY_SOUND, true);
}

public void OnMapEnd()
{
    for (int i = 0; i <= MAXENTITIES; i++)
    {
        delete g_hDeleteTimer[i];
        g_iPackRef[i] = INVALID_ENT_REFERENCE;
        g_iPendingUserId[i] = 0;
    }
}

public void OnPluginEnd()
{
    for (int i = MaxClients + 1; i <= MAXENTITIES; i++)
    {
        delete g_hDeleteTimer[i];
        if (IsTrackedPack(i))
        {
            int remaining = g_iInitialCount[i] - g_iSuccessfulUses[i];
            SetEntData(i, g_iUseCountOffset, remaining > 0 ? remaining : 1, 4, true);
        }
    }
}

void ResetAllUsedUpgrades()
{
    for (int i = 1; i <= MaxClients; i++)
    {
        delete g_aUsedUpgrades[i];
        g_aUsedUpgrades[i] = new ArrayList();
        g_fLastDenySound[i] = 0.0;
    }
}

public void OnClientDisconnect(int client)
{
    g_aUsedUpgrades[client].Clear();
    RequestFrame(RefreshAllPacks);
}

void EventRoundStart(Event event, const char[] name, bool dontBroadcast)
{
    ResetAllUsedUpgrades();
    for (int i = MaxClients + 1; i <= MAXENTITIES; i++)
    {
        if (!IsTrackedPack(i)) continue;
        delete g_hDeleteTimer[i];
        g_iSuccessfulUses[i] = 0;
        g_iPendingUserId[i] = 0;
    }
    RequestFrame(RefreshAllPacks);
}

void OnBotSwap(Event event, const char[] name, bool dontBroadcast)
{
    int bot = GetClientOfUserId(event.GetInt("bot"));
    int player = GetClientOfUserId(event.GetInt("player"));
    if (bot < 1 || bot > MaxClients || player < 1 || player > MaxClients)
        return;
    if (StrEqual(name, "player_bot_replace"))
        MoveUsedUpgrades(player, bot);
    else
        MoveUsedUpgrades(bot, player);
    RequestFrame(RefreshAllPacks);
}

void MoveUsedUpgrades(int from, int to)
{
    for (int i = 0; i < g_aUsedUpgrades[from].Length; i++)
    {
        int ref = g_aUsedUpgrades[from].Get(i);
        if (g_aUsedUpgrades[to].FindValue(ref) == -1)
            g_aUsedUpgrades[to].Push(ref);
    }
    g_aUsedUpgrades[from].Clear();
}

void HookExistingPacks()
{
    int entity = -1;
    while ((entity = FindEntityByClassname(entity, "upgrade_ammo_explosive")) != -1)
        HookPack(entity, true);
    entity = -1;
    while ((entity = FindEntityByClassname(entity, "upgrade_ammo_incendiary")) != -1)
        HookPack(entity, false);
}

public void OnEntityCreated(int entity, const char[] classname)
{
    if (StrEqual(classname, "upgrade_ammo_explosive") || StrEqual(classname, "upgrade_ammo_incendiary"))
        RequestFrame(HookPackNextFrame, EntIndexToEntRef(entity));
}

void HookPackNextFrame(int ref)
{
    int entity = EntRefToEntIndex(ref);
    if (!IsValidEntityIndex(entity) || !IsValidEntity(entity))
        return;
    char classname[64];
    GetEntityClassname(entity, classname, sizeof(classname));
    if (StrEqual(classname, "upgrade_ammo_explosive") || StrEqual(classname, "upgrade_ammo_incendiary"))
        HookPack(entity, StrEqual(classname, "upgrade_ammo_explosive"));
}

void HookPack(int entity, bool explosive)
{
    if (!IsValidEntityIndex(entity) || !IsValidEntity(entity))
        return;
    int ref = EntIndexToEntRef(entity);
    if (g_iPackRef[entity] == ref)
        return;
    g_iPackRef[entity] = ref;
    g_iPendingUserId[entity] = 0;
    g_iSuccessfulUses[entity] = 0;
    g_iInitialCount[entity] = GetEntData(entity, g_iUseCountOffset, 4);
    if (g_iInitialCount[entity] < 1 || g_iInitialCount[entity] > USE_CAPACITY)
        SetFailState("Invalid upgrade pack use counter at offset %d: %d", g_iUseCountOffset, g_iInitialCount[entity]);
    g_bExplosive[entity] = explosive;
    SDKHook(entity, SDKHook_Use, OnUpgradeUse);
    SDKHook(entity, SDKHook_UsePost, OnUpgradeUsePost);
    RefreshUsedMask(entity);
}

public void OnEntityDestroyed(int entity)
{
    if (!IsValidEntityIndex(entity))
        return;
    int ref = g_iPackRef[entity];
    delete g_hDeleteTimer[entity];
    g_iPackRef[entity] = INVALID_ENT_REFERENCE;
    g_iPendingUserId[entity] = 0;
    if (ref != INVALID_ENT_REFERENCE)
    {
        for (int i = 1; i <= MaxClients; i++)
        {
            int index = g_aUsedUpgrades[i].FindValue(ref);
            if (index != -1)
                g_aUsedUpgrades[i].Erase(index);
        }
    }
}

Action OnUpgradeUse(int entity, int activator, int caller, UseType type, float value)
{
    if (!IsTrackedPack(entity))
        return Plugin_Continue;
    g_iPendingUserId[entity] = 0;
    int client = isPlayerSurvivor(activator) ? activator : caller;
    if (!isPlayerAliveSurvivor(client) || GetPlayerWeaponSlot(client, 0) == -1)
        return Plugin_Continue;
    int ref = EntIndexToEntRef(entity);
    if (g_aUsedUpgrades[client].FindValue(ref) != -1)
    {
        PlayDenySound(client);
        RefreshUsedMask(entity);
        return Plugin_Handled;
    }
    // The native Use routine decrements this int only after AddUpgrade succeeds.
    SetEntData(entity, g_iUseCountOffset, USE_CAPACITY, 4, true);
    SetEntProp(entity, Prop_Send, "m_iUsedBySurvivorsMask", 0);
    g_iPendingUserId[entity] = GetClientUserId(client);
    return Plugin_Continue;
}

void OnUpgradeUsePost(int entity, int activator, int caller, UseType type, float value)
{
    if (!IsTrackedPack(entity))
        return;
    int client = GetClientOfUserId(g_iPendingUserId[entity]);
    g_iPendingUserId[entity] = 0;
    if (!isPlayerSurvivor(client))
        return;
    if (GetEntData(entity, g_iUseCountOffset, 4) != USE_CAPACITY - 1)
    {
        RefreshUsedMask(entity);
        return;
    }
    int ref = EntIndexToEntRef(entity);
    if (g_aUsedUpgrades[client].FindValue(ref) == -1)
    {
        g_aUsedUpgrades[client].Push(ref);
        g_iSuccessfulUses[entity]++;
        ApplyAmmoMultiplier(client, entity);
        AuditPickup(client, entity);
    }
    RefreshUsedMask(entity);
    StartPackTimer(entity);
    // Never delete inside the native Use call, before the last player receives ammo.
    RequestFrame(CheckPackNextFrame, ref);
}

void RefreshUsedMask(int entity)
{
    int ref = EntIndexToEntRef(entity);
    int usedCharacters, pendingCharacters;
    for (int i = 1; i <= MaxClients; i++)
    {
        if (!isPlayerSurvivor(i))
            continue;
        int character = GetEntProp(i, Prop_Send, "m_survivorCharacter");
        if (character < 0 || character > 7)
            continue;
        if (g_aUsedUpgrades[i].FindValue(ref) == -1)
            pendingCharacters |= 1 << character;
        else
            usedCharacters |= 1 << character;
    }
    // Preserve bot hints only when everyone sharing that model has claimed it.
    SetEntProp(entity, Prop_Send, "m_iUsedBySurvivorsMask", usedCharacters & ~pendingCharacters);
}

void CheckPackNextFrame(int ref)
{
    int entity = EntRefToEntIndex(ref);
    if (IsTrackedPack(entity))
        CheckKillPackage(entity);
}

void CheckKillPackage(int entity)
{
    int ref = EntIndexToEntRef(entity);
    int survivors;
    for (int i = 1; i <= MaxClients; i++)
    {
        if (!isPlayerSurvivor(i))
            continue;
        survivors++;
        if (g_aUsedUpgrades[i].FindValue(ref) == -1)
            return;
    }
    if (survivors > 0 && g_iSuccessfulUses[entity] > 0)
        RemoveEntity(entity);
}

void RefreshAllPacks(any unused = 0)
{
    for (int i = MaxClients + 1; i <= MAXENTITIES; i++)
    {
        if (IsTrackedPack(i))
        {
            RefreshUsedMask(i);
            CheckKillPackage(i);
        }
    }
}

void ApplyAmmoMultiplier(int client, int entity)
{
    float multiplier = g_bExplosive[entity] ? g_cvExplosiveMulti.FloatValue : g_cvIncendiaryMulti.FloatValue;
    if (multiplier <= 1.0)
        return;
    int weapon = GetPlayerWeaponSlot(client, 0);
    if (weapon == -1)
        return;
    int amount = RoundToFloor(GetEntProp(weapon, Prop_Send, "m_nUpgradedPrimaryAmmoLoaded") * multiplier);
    SetEntProp(weapon, Prop_Send, "m_nUpgradedPrimaryAmmoLoaded", amount > 254 ? 254 : amount);
}

void StartPackTimer(int entity)
{
    if (g_hDeleteTimer[entity] != null || g_cvClearTime.FloatValue <= 0.0)
        return;
    DataPack data;
    // Owned timer: map-end and entity destruction explicitly cancel and null it.
    g_hDeleteTimer[entity] = CreateDataTimer(g_cvClearTime.FloatValue, TimerRemovePack, data);
    data.WriteCell(EntIndexToEntRef(entity));
}

Action TimerRemovePack(Handle timer, DataPack data)
{
    data.Reset();
    int entity = EntRefToEntIndex(data.ReadCell());
    if (IsTrackedPack(entity) && g_hDeleteTimer[entity] == timer)
    {
        g_hDeleteTimer[entity] = null;
        RemoveEntity(entity);
    }
    return Plugin_Stop;
}

void PlayDenySound(int client)
{
    if (!g_cvDeniedSound.BoolValue || IsFakeClient(client))
        return;
    float now = GetEngineTime();
    if (now - g_fLastDenySound[client] >= 2.0)
    {
        EmitSoundToClient(client, DENY_SOUND, client, SNDCHAN_ITEM);
        g_fLastDenySound[client] = now;
    }
}

void AuditPickup(int client, int entity)
{
    LogMessage("upgrade_pickup epoch=%d entity=%d ref=%d userid=%d explosive=%d successful_uses=%d", GetTime(), entity,
        EntIndexToEntRef(entity), GetClientUserId(client), g_bExplosive[entity], g_iSuccessfulUses[entity]);
}

bool isPlayerSurvivor(int client)
{
    return client > 0 && client <= MaxClients && IsClientInGame(client) && GetClientTeam(client) == 2;
}

bool isPlayerAliveSurvivor(int client)
{
    return isPlayerSurvivor(client) && IsPlayerAlive(client);
}

bool IsValidEntityIndex(int entity)
{
    return entity > MaxClients && entity <= MAXENTITIES;
}

bool IsTrackedPack(int entity)
{
    return IsValidEntityIndex(entity) && g_iPackRef[entity] != INVALID_ENT_REFERENCE && EntRefToEntIndex(g_iPackRef[entity]) == entity;
}

Action CommandStatus(int client, int args)
{
    int packs, survivors, timers;
    for (int i = 1; i <= MaxClients; i++)
        if (isPlayerSurvivor(i)) survivors++;
    for (int i = MaxClients + 1; i <= MAXENTITIES; i++)
    {
        if (!IsTrackedPack(i)) continue;
        packs++;
        if (g_hDeleteTimer[i] != null) timers++;
    }
    ReplyToCommand(client, "[upgradepack] v" ... PLUGIN_VERSION ... " offset=%d survivors=%d packs=%d timers=%d incendiary=%.3f explosive=%.3f clear_time=%.1f", g_iUseCountOffset,
        survivors, packs, timers, g_cvIncendiaryMulti.FloatValue, g_cvExplosiveMulti.FloatValue, g_cvClearTime.FloatValue);
    return Plugin_Handled;
}
