#pragma semicolon 1
#pragma newdecls required

#include <sourcemod>
#include <sdktools>

#define HOTEL_MAP "c1m1_hotel"
#define PANEL_MODEL "models/props_equipment/elevator_buttons.mdl"
#define ARRIVAL_GRACE 8.0
#define PRESS_COOLDOWN 2.0
#define TEAM_SURVIVOR 2
#define INVALID_REF INVALID_ENT_REFERENCE

// The lower landing reuses both door targetnames. These Hammer IDs are the
// original upper panels, parented to the car, in the stock Hotel BSP.
#define TOP_DOOR_1_ID 334258
#define TOP_DOOR_2_ID 334272
#define CAR_ID 3328975
#define INSIDE_BUTTON_ID 576256
#define DEPARTURE_RELAY_ID 629960

public Plugin myinfo =
{
    name = "Hotel Elevator Backup Switch",
    author = "FastBot",
    description = "Adds an emergency upper-landing elevator switch for Dead Center Hotel",
    version = "1.0.1",
    url = ""
};

enum ElevatorState
{
    State_Grace,
    State_Unavailable,
    State_Departed,
    State_Moving,
    State_Open,
    State_Stalled
};

Handle g_Timer;
bool g_RoundActive;
bool g_Departed;
bool g_SpawnFailed;
float g_ReadyTime;
float g_NextPress;
int g_ExpectedRelay = INVALID_REF;
int g_OutsideSwitch = INVALID_REF;
int g_OutsidePanel = INVALID_REF;

public void OnPluginStart()
{
    HookEvent("round_start", Event_RoundStart, EventHookMode_PostNoCopy);
    HookEvent("round_end", Event_RoundEnd, EventHookMode_PostNoCopy);
    RegAdminCmd("sm_hotel_elevator_status", Command_Status, ADMFLAG_CONFIG, "Show the Hotel backup switch state");
}

public void OnMapStart()
{
    char mapName[64];
    GetCurrentMap(mapName, sizeof(mapName));
    if (!StrEqual(mapName, HOTEL_MAP))
        return;

    PrecacheModel(PANEL_MODEL, true);
    BeginRound();
    g_Timer = CreateTimer(0.5, Timer_CheckDoors, _, TIMER_REPEAT);
}

public void OnMapEnd()
{
    delete g_Timer;
    EndRound();
}

public void OnPluginEnd()
{
    EndRound();
}

public void Event_RoundStart(Event event, const char[] name, bool dontBroadcast)
{
    if (g_Timer != null)
        BeginRound();
}

public void Event_RoundEnd(Event event, const char[] name, bool dontBroadcast)
{
    EndRound();
}

void BeginRound()
{
    EndRound();
    g_RoundActive = true;
    g_Departed = false;
    g_SpawnFailed = false;
    g_ReadyTime = GetGameTime() + ARRIVAL_GRACE;
    g_NextPress = 0.0;
}

void EndRound()
{
    g_RoundActive = false;
    if (IsValidEntity(g_ExpectedRelay))
        UnhookSingleEntityOutput(g_ExpectedRelay, "OnTrigger", OnDeparture);
    g_ExpectedRelay = INVALID_REF;
    RemoveSwitch();
}

public Action Timer_CheckDoors(Handle timer)
{
    int door1, door2;
    ElevatorState state = ReadState(door1, door2);
    if (state == State_Stalled && !g_SpawnFailed)
    {
        if (EntRefToEntIndex(g_OutsideSwitch) == INVALID_ENT_REFERENCE)
            SpawnSwitch();
    }
    else if (state != State_Moving || GetGameTime() >= g_NextPress)
    {
        RemoveSwitch();
    }
    return Plugin_Continue;
}

ElevatorState ReadState(int &door1, int &door2)
{
    if (!g_RoundActive || GetGameTime() < g_ReadyTime)
        return State_Grace;
    if (g_Departed)
        return State_Departed;

    int relay = FindMapEntity("logic_relay", DEPARTURE_RELAY_ID);
    int car = FindMapEntity("func_elevator", CAR_ID);
    int insideButton = FindMapEntity("func_button", INSIDE_BUTTON_ID);
    door1 = FindMapEntity("func_movelinear", TOP_DOOR_1_ID);
    door2 = FindMapEntity("func_movelinear", TOP_DOOR_2_ID);
    if (relay == -1 || car == -1 || insideButton == -1 || door1 == -1 || door2 == -1)
        return State_Unavailable;

    // Respect any intentional call button installed by a competitive config.
    if (HasCompetitiveSwitch())
        return State_Unavailable;

    // SDKTools already returns a serial-numbered reference for logic_relay.
    if (g_ExpectedRelay != relay)
    {
        HookSingleEntityOutput(relay, "OnTrigger", OnDeparture);
        g_ExpectedRelay = relay;
    }

    float carOrigin[3], firstOrigin[3], secondOrigin[3];
    GetEntPropVector(car, Prop_Data, "m_vecAbsOrigin", carOrigin);
    GetEntPropVector(door1, Prop_Data, "m_vecAbsOrigin", firstOrigin);
    GetEntPropVector(door2, Prop_Data, "m_vecAbsOrigin", secondOrigin);

    if (!CarAtUpperLanding(carOrigin[2]) || IsMoving(car))
        return State_Departed;
    if (IsMoving(door1) || IsMoving(door2))
        return State_Moving;

    return UpperDoorsOpen(firstOrigin[0], secondOrigin[0]) ? State_Open : State_Stalled;
}

bool CarAtUpperLanding(float z)
{
    // Stock start origin is 2460. The map's top floor key is 2464.
    return z >= 2452.0 && z <= 2472.0;
}

bool UpperDoorsOpen(float firstX, float secondX)
{
    // Each panel travels 52 units away from the center, from 2196 and 2140.
    return firstX >= 2244.0 && secondX <= 2092.0;
}

bool IsMoving(int entity)
{
    float velocity[3];
    GetEntPropVector(entity, Prop_Data, "m_vecVelocity", velocity);
    return GetVectorLength(velocity, true) > 1.0;
}

int FindMapEntity(const char[] classname, int hammerId)
{
    int entity = -1;
    while ((entity = FindEntityByClassname(entity, classname)) != -1)
    {
        if (GetEntProp(entity, Prop_Data, "m_iHammerID") == hammerId)
            return entity;
    }
    return -1;
}

bool HasCompetitiveSwitch()
{
    int entity = -1;
    char name[64];
    while ((entity = FindEntityByClassname(entity, "func_button")) != -1)
    {
        GetEntPropString(entity, Prop_Data, "m_iName", name, sizeof(name));
        if (StrEqual(name, "call_elevator_button"))
            return true;
    }
    return false;
}

void SpawnSwitch()
{
    // Panel and use brush placement use the original BSP model and the layout
    // documented by ZoneMod. The brush is stationary and uses the Use key.
    int panel = CreateEntityByName("prop_dynamic");
    if (panel == -1)
    {
        SwitchCreationFailed("prop_dynamic allocation");
        return;
    }
    g_OutsidePanel = EntIndexToEntRef(panel);
    DispatchKeyValue(panel, "targetname", "hotel_elevator_backup_panel");
    DispatchKeyValue(panel, "model", PANEL_MODEL);
    DispatchKeyValue(panel, "origin", "2048 5696 2516.17");
    DispatchKeyValue(panel, "angles", "0 270 0");
    DispatchKeyValue(panel, "solid", "0");
    DispatchKeyValue(panel, "disableshadows", "1");
    DispatchKeyValue(panel, "glowrange", "384");
    DispatchKeyValue(panel, "glowcolor", "255 210 48");
    if (!DispatchSpawn(panel))
    {
        SwitchCreationFailed("prop_dynamic spawn");
        return;
    }
    ActivateEntity(panel);
    AcceptEntityInput(panel, "StartGlowing");

    int button = CreateEntityByName("func_button");
    if (button == -1)
    {
        SwitchCreationFailed("func_button allocation");
        return;
    }
    g_OutsideSwitch = EntIndexToEntRef(button);
    DispatchKeyValue(button, "targetname", "hotel_elevator_backup_switch");
    DispatchKeyValue(button, "model", "*5");
    DispatchKeyValue(button, "origin", "2048 5706 2884.89");
    DispatchKeyValue(button, "spawnflags", "1025");
    DispatchKeyValue(button, "wait", "0.5");
    DispatchKeyValue(button, "rendermode", "10");
    if (!DispatchSpawn(button))
    {
        SwitchCreationFailed("func_button spawn");
        return;
    }
    ActivateEntity(button);
    HookSingleEntityOutput(button, "OnPressed", OnSwitchPressed);
    LogMessage("Hotel upper elevator doors stalled. Backup switch available.");
}

void SwitchCreationFailed(const char[] stage)
{
    g_SpawnFailed = true;
    RemoveSwitch();
    LogError("Hotel backup switch creation failed at %s", stage);
}

public void OnSwitchPressed(const char[] output, int caller, int activator, float delay)
{
    if (caller != EntRefToEntIndex(g_OutsideSwitch) || activator <= 0 || activator > MaxClients)
        return;
    if (!IsClientInGame(activator) || IsFakeClient(activator) || !IsPlayerAlive(activator)
        || GetClientTeam(activator) != TEAM_SURVIVOR || GetGameTime() < g_NextPress)
        return;

    int door1, door2;
    if (ReadState(door1, door2) != State_Stalled)
        return;

    g_NextPress = GetGameTime() + PRESS_COOLDOWN;
    bool firstAccepted = AcceptEntityInput(door1, "Open", activator, caller);
    bool secondAccepted = AcceptEntityInput(door2, "Open", activator, caller);
    LogMessage("Hotel backup switch used by userid=%d. Open input accepted: door1=%d door2=%d",
        GetClientUserId(activator), firstAccepted, secondAccepted);
}

public void OnDeparture(const char[] output, int caller, int activator, float delay)
{
    g_Departed = true;
    RemoveSwitch();
}

void RemoveSwitch()
{
    RemoveByRef(g_OutsideSwitch);
    RemoveByRef(g_OutsidePanel);
}

void RemoveByRef(int &ref)
{
    int entity = EntRefToEntIndex(ref);
    ref = INVALID_REF;
    if (entity != INVALID_ENT_REFERENCE)
        RemoveEntity(entity);
}

public Action Command_Status(int client, int args)
{
    if (g_Timer == null)
    {
        ReplyToCommand(client, "[hotel-elevator] inactive: map is not c1m1_hotel");
        return Plugin_Handled;
    }

    static const char stateNames[][] = {"waiting", "unavailable", "departed", "moving", "open", "stalled"};
    int door1, door2;
    ElevatorState state = ReadState(door1, door2);
    ReplyToCommand(client, "[hotel-elevator] state=%s switch=%d spawn_failed=%d doors=%d,%d",
        stateNames[state], EntRefToEntIndex(g_OutsideSwitch), g_SpawnFailed, door1, door2);
    return Plugin_Handled;
}
