#pragma semicolon 1
#pragma newdecls required

#include <sourcemod>
#include <sdktools>
#include <dhooks>

#define PLUGIN_NAME "L4D2 Depleted Weapon Replacement"
#define SETTINGS "l4d2_depleted_weapon"

public Plugin myinfo =
{
    name = PLUGIN_NAME,
    author = "FastBot",
    description = "Gives a replacement after an M60 or chainsaw is automatically discarded empty.",
    version = "1.0.0"
};

enum
{
    Slot_Primary,
    Slot_Secondary,
    Slot_Count
};

static const char g_PrimaryWeapons[][] =
{
    "weapon_smg", "weapon_smg_silenced", "weapon_pumpshotgun", "weapon_shotgun_chrome"
};

DynamicDetour g_Exhaustion[Slot_Count];
int g_OwnerUserId[Slot_Count];
int g_RoundGeneration;
bool g_RoundClosing;
ConVar g_Enabled;
ConVar g_Bots;

public void OnPluginStart()
{
    if (GetEngineVersion() != Engine_Left4Dead2)
        SetFailState("Left 4 Dead 2 is required.");

    GameData data = new GameData(SETTINGS);
    if (data == null)
        SetFailState("Missing l4d2_depleted_weapon gamedata.");

    g_Exhaustion[Slot_Primary] = DynamicDetour.FromConf(data, "CRifle_M60::PrimaryAttack");
    g_Exhaustion[Slot_Secondary] = DynamicDetour.FromConf(data, "CChainsaw::ItemPostFrame");
    delete data;

    if (g_Exhaustion[Slot_Primary] == null || g_Exhaustion[Slot_Secondary] == null
        || !g_Exhaustion[Slot_Primary].Enable(Hook_Pre, M60Pre)
        || !g_Exhaustion[Slot_Primary].Enable(Hook_Post, M60Post)
        || !g_Exhaustion[Slot_Secondary].Enable(Hook_Pre, ChainsawPre)
        || !g_Exhaustion[Slot_Secondary].Enable(Hook_Post, ChainsawPost))
        SetFailState("Could not hook weapon exhaustion on this game build.");

    g_Enabled = CreateConVar(SETTINGS ... "_enable", "1", "Replace automatically discarded depleted weapons.", _, true, 0.0, true, 1.0);
    g_Bots = CreateConVar(SETTINGS ... "_bots", "0", "Also replace weapons for survivor bots.", _, true, 0.0, true, 1.0);
    AutoExecConfig(true, SETTINGS);

    HookEvent("round_start", OnRoundStart, EventHookMode_PostNoCopy);
    HookEvent("round_end", OnRoundClosing, EventHookMode_Pre);
    HookEvent("map_transition", OnRoundClosing, EventHookMode_Pre);
    HookEvent("finale_vehicle_leaving", OnRoundClosing, EventHookMode_Pre);
}

public void OnMapStart()
{
    g_RoundClosing = false;
}

public void OnMapEnd()
{
    g_RoundClosing = true;
    g_RoundGeneration++;
}

void OnRoundStart(Event event, const char[] name, bool dontBroadcast)
{
    g_RoundClosing = false;
    g_RoundGeneration++;
}

void OnRoundClosing(Event event, const char[] name, bool dontBroadcast)
{
    g_RoundClosing = true;
    g_RoundGeneration++;
}

public MRESReturn M60Pre(int weapon)
{
    CaptureOwner(weapon, Slot_Primary);
    return MRES_Ignored;
}

public MRESReturn M60Post(int weapon)
{
    ScheduleReplacement(weapon, Slot_Primary);
    return MRES_Ignored;
}

public MRESReturn ChainsawPre(int weapon)
{
    CaptureOwner(weapon, Slot_Secondary);
    return MRES_Ignored;
}

public MRESReturn ChainsawPost(int weapon)
{
    ScheduleReplacement(weapon, Slot_Secondary);
    return MRES_Ignored;
}

bool CanReceive(int client)
{
    return g_Enabled.BoolValue && !g_RoundClosing
        && client > 0 && client <= MaxClients && IsClientInGame(client)
        && GetClientTeam(client) == 2 && IsPlayerAlive(client)
        && (g_Bots.BoolValue || !IsFakeClient(client))
        && !GetEntProp(client, Prop_Send, "m_isIncapacitated")
        && !GetEntProp(client, Prop_Send, "m_isHangingFromLedge");
}

void CaptureOwner(int weapon, int slot)
{
    g_OwnerUserId[slot] = 0;
    if (!g_Enabled.BoolValue || g_RoundClosing)
        return;

    int client = GetEntPropEnt(weapon, Prop_Send, "m_hOwnerEntity");
    if (CanReceive(client) && GetPlayerWeaponSlot(client, slot) == weapon
        && GetEntPropEnt(client, Prop_Send, "m_hActiveWeapon") == weapon)
        g_OwnerUserId[slot] = GetClientUserId(client);
}

void ScheduleReplacement(int weapon, int slot)
{
    int userId = g_OwnerUserId[slot];
    g_OwnerUserId[slot] = 0;
    if (!userId)
        return;

    int client = GetClientOfUserId(userId);
    if (!CanReceive(client) || !IsValidEntity(weapon) || GetEntProp(weapon, Prop_Send, "m_iClip1") > 0)
        return;

    int current = GetPlayerWeaponSlot(client, slot);
    if (current == weapon)
        return;

    // Chainsaw exhaustion can supply a pistol inside ItemPostFrame.
    if (current != -1 && (slot != Slot_Secondary || !IsClass(current, "weapon_pistol")))
        return;

    DataPack details = new DataPack();
    details.WriteCell(userId);
    details.WriteCell(slot);
    details.WriteCell(current == -1 ? INVALID_ENT_REFERENCE : EntIndexToEntRef(current));
    details.WriteCell(g_RoundGeneration);
    RequestFrame(ReplaceWeapon, details);
}

bool IsClass(int entity, const char[] expected)
{
    char classname[32];
    GetEntityClassname(entity, classname, sizeof classname);
    return StrEqual(classname, expected);
}

void ReplaceWeapon(DataPack details)
{
    details.Reset();
    int client = GetClientOfUserId(details.ReadCell());
    int slot = details.ReadCell();
    int pistolRef = details.ReadCell();
    int roundGeneration = details.ReadCell();
    delete details;

    if (!CanReceive(client) || roundGeneration != g_RoundGeneration)
        return;

    int current = GetPlayerWeaponSlot(client, slot);
    int pistol = EntRefToEntIndex(pistolRef);
    if (current != -1 && current != pistol)
        return;

    if (slot == Slot_Primary)
    {
        int pick = GetRandomInt(0, sizeof g_PrimaryWeapons - 1);
        GivePlayerItem(client, g_PrimaryWeapons[pick]);
        return;
    }

    char melee[64];
    if (!SelectMelee(melee, sizeof melee))
        return;

    if (current != -1 && !RemovePlayerItem(client, current))
        return;

    if (GivePlayerItem(client, melee) != -1)
    {
        if (current != -1 && IsValidEntity(current))
            RemoveEntity(current);
    }
    else if (current != -1 && IsValidEntity(current))
        EquipPlayerWeapon(client, current);
}

bool SelectMelee(char[] melee, int length)
{
    int table = FindStringTable("meleeweapons");
    if (table == INVALID_STRING_TABLE)
        return false;

    int count = GetStringTableNumStrings(table);
    int start = count > 0 ? GetRandomInt(0, count - 1) : 0;
    for (int i; i < count; i++)
    {
        ReadStringTable(table, (start + i) % count, melee, length);
        if (melee[0] && !StrEqual(melee, "chainsaw", false))
            return true;
    }
    return false;
}
