#pragma semicolon 1
#pragma newdecls required

#include <sourcemod>
#include <sdktools>
#include <sdkhooks>

#define PLUGIN_VERSION "1.2"
#define CUESOUND "level/popup.wav"

#define CVAR_FLAGS 		FCVAR_NOTIFY

int hMode;
int hflag;
int hMultiplier;
int hLimit;
ConVar g_modeCvar;
ConVar g_enableCvar;
ConVar g_multiplierCvar;
ConVar g_limitCvar;

bool bCueAllowed[MAXPLAYERS+1] = { false };
int bBunnyhopEnable[MAXPLAYERS+1];
int iOffset = 0;
int iDirectionCache[MAXPLAYERS+1] = { 0 };

public Plugin myinfo=
{
	name="bunnyhop+",
	author="coleo",
	description="A fully featured bunnyhop plugin for Left",
	version=PLUGIN_VERSION,
	url=""
}

public void OnPluginStart()
{
	CreateConVar("l4d_bunnyhop_version", PLUGIN_VERSION, "version of bunnyhop+", CVAR_FLAGS);

	g_modeCvar = CreateConVar("l4d_bunnyhop_mode", "1", "插件模式 (0)禁用 (1)开启连跳 (2)连跳训练模式", CVAR_FLAGS, true, 0.0, true, 2.0);
	g_enableCvar = CreateConVar("l4d_bunnyhop_enable", "0", "是否默认开启连跳功能(需要插件模式设置为1) (0)禁用 (1)默认开启连跳", CVAR_FLAGS, true, 0.0, true, 1.0);
	g_multiplierCvar = CreateConVar("l4d_bunnyhop_multiplier", "50", "每次连跳成功后奖励玩家加速的值.", CVAR_FLAGS, true, 0.0, true, 200.0);
	g_limitCvar = CreateConVar("l4d_bunnyhop_limit", "500", "连跳速度上限", CVAR_FLAGS, true, 0.0, true, 10000.0);
	hMode = g_modeCvar.IntValue;
	hflag = g_enableCvar.IntValue;
	hMultiplier = g_multiplierCvar.IntValue;
	hLimit = g_limitCvar.IntValue;
	HookConVarChange(g_modeCvar, OnBunnyhopCvarChanged);
	HookConVarChange(g_enableCvar, OnBunnyhopCvarChanged);
	HookConVarChange(g_multiplierCvar, OnBunnyhopCvarChanged);
	HookConVarChange(g_limitCvar, OnBunnyhopCvarChanged);

	HookEvent("player_jump_apex", Event_PlayerJumpApex);

	RegAdminCmd("sm_rb", Command_Setflag, ADMFLAG_ROOT, "管理员打开或者关闭连跳总开关");

	RegConsoleCmd("sm_bhop", Command_Autobhop, "玩家开关自动连跳");
	RegConsoleCmd("sm_onrb", Command_Onbhop, "玩家开启自动连跳");
	RegConsoleCmd("sm_offrb", Command_Offbhop, "玩家关闭自动连跳");

	AutoExecConfig(true, "l4d2_bunnyhop");
}

public void OnConfigsExecuted()
{
	SyncBunnyhopState();
}

public void OnBunnyhopCvarChanged(ConVar cvar, const char[] oldValue, const char[] newValue)
{
	SyncBunnyhopState();
}

void SyncBunnyhopState()
{
	hMode = g_modeCvar.IntValue;
	hflag = g_enableCvar.IntValue;
	hMultiplier = g_multiplierCvar.IntValue;
	hLimit = g_limitCvar.IntValue;
	for (int i = 1; i <= MaxClients; i++)
	{
		if (IsClientInGame(i) && GetClientTeam(i) == 2 && !IsFakeClient(i))
		{
			bBunnyhopEnable[i] = hflag;
		}
	}
}

public void OnMapStart()
{
	PrecacheSound(CUESOUND, true);
	SyncBunnyhopState();

	for(int i=1; i <= MaxClients; i++)
	{
		if(IsClientConnected(i) && IsClientInGame(i) && GetClientTeam(i) == 2 && !IsFakeClient(i))
			bBunnyhopEnable[i] = hflag;
	}
}

public void OnClientPutInServer(int client)
{
	bBunnyhopEnable[client] = hflag;
}

public Action Command_Setflag(int client, int args)
{
	if (args > 1)
	{
		ReplyToCommand(client, "[SM] 用法: sm_rb [0|1]，不带参数切换连跳，设置会永久保存.");
		return Plugin_Handled;
	}

	bool enabled = !hflag;
	if (args == 1)
	{
		char value[8];
		GetCmdArg(1, value, sizeof(value));
		if (!StrEqual(value, "0") && !StrEqual(value, "1"))
		{
			ReplyToCommand(client, "[SM] 用法: sm_rb [0|1]，不带参数切换连跳，设置会永久保存.");
			return Plugin_Handled;
		}
		enabled = StrEqual(value, "1");
	}

	int oldMode = hMode;
	int oldFlag = hflag;
	if (enabled && hMode != 1)
	{
		g_modeCvar.IntValue = 1;
	}
	g_enableCvar.BoolValue = enabled;
	SyncBunnyhopState();
	if (!SaveBunnyhopConfig())
	{
		g_modeCvar.IntValue = oldMode;
		g_enableCvar.IntValue = oldFlag;
		SyncBunnyhopState();
		ReplyToCommand(client, "[SM] 连跳切换失败：配置无法保存，原状态保持不变.");
		return Plugin_Handled;
	}

	PrintToChatAll("\x04★ \x01管理员已%s连跳，设置已永久保存.", enabled ? "开启" : "关闭");
	return Plugin_Handled;
}

bool SaveBunnyhopConfig()
{
	char path[PLATFORM_MAX_PATH], temp[PLATFORM_MAX_PATH];
	BuildPath(Path_SM, path, sizeof(path), "../../cfg/sourcemod/l4d2_bunnyhop.cfg");
	Format(temp, sizeof(temp), "%s.vote.tmp", path);

	File input = OpenFile(path, "r");
	File output = OpenFile(temp, "w");
	if (output == null)
	{
		delete input;
		LogError("Cannot write bunnyhop config: %s", temp);
		return false;
	}

	char line[1024], trimmed[1024], key[128];
	int modeMatches;
	int enableMatches;
	bool success = true;
	if (input != null)
	{
		while (input.ReadLine(line, sizeof(line)))
		{
			int length = strlen(line);
			if (length >= sizeof(line) - 1)
			{
				success = false;
				break;
			}
			strcopy(trimmed, sizeof(trimmed), line);
			TrimString(trimmed);
			key[0] = '\0';
			BreakString(trimmed, key, sizeof(key));
			if (StrEqual(key, "l4d_bunnyhop_mode"))
			{
				modeMatches++;
				success = output.WriteLine("l4d_bunnyhop_mode \"%d\"", hMode);
			}
			else if (StrEqual(key, "l4d_bunnyhop_enable"))
			{
				enableMatches++;
				success = output.WriteLine("l4d_bunnyhop_enable \"%d\"", hflag ? 1 : 0);
			}
			else
			{
				success = output.WriteString(line, false);
				if (success && (length == 0 || line[length - 1] != '\n'))
				{
					success = output.WriteString("\n", false);
				}
			}
			if (!success)
			{
				break;
			}
		}
		success = success && input.EndOfFile();
	}
	else
	{
		success = output.WriteLine("l4d_bunnyhop_mode \"%d\"", hMode)
			&& output.WriteLine("l4d_bunnyhop_enable \"%d\"", hflag ? 1 : 0)
			&& output.WriteLine("l4d_bunnyhop_multiplier \"%d\"", hMultiplier)
			&& output.WriteLine("l4d_bunnyhop_limit \"%d\"", hLimit);
		modeMatches = 1;
		enableMatches = 1;
	}
	if (success && modeMatches == 0)
	{
		success = output.WriteLine("l4d_bunnyhop_mode \"%d\"", hMode);
	}
	if (success && enableMatches == 0)
	{
		success = output.WriteLine("l4d_bunnyhop_enable \"%d\"", hflag ? 1 : 0);
	}
	success = success && output.Flush();
	delete input;
	delete output;
	if (success && RenameFile(path, temp))
	{
		return true;
	}
	DeleteFile(temp);
	LogError("Bunnyhop config not replaced: %s", path);
	return false;
}

public Action Command_Autobhop(int client, int args)
{
	if(!hflag || hMode != 1)
	{
		PrintHintText(client, "管理员未开启连跳功能");
		return Plugin_Handled;
	}

	if (bBunnyhopEnable[client])
	{
		bBunnyhopEnable[client] = 0;
		PrintToChat(client, "\x04★ \x01连跳已关闭,输入指令 \x05!onrb \x01开启连跳.");
		PrintHintText(client, "连跳已关闭");
	}
	else
	{
		bBunnyhopEnable[client] = 1;
		PrintToChat(client, "\x04★ \x01连跳已开启,输入指令 \x05!offrb \x01关闭连跳.");
		//PrintHintText(client, "连跳已开启,速度上限 %d", hLimit);
	}
	return Plugin_Handled;
}

public Action Command_Onbhop(int client, int args)
{
	if(!hflag || hMode != 1)
	{
		PrintHintText(client, "管理员未开启连跳功能");
		return Plugin_Handled;
	}

	bBunnyhopEnable[client] = 1;
	PrintToChat(client, "\x04★ \x01连跳已开启,输入指令 \x05!offrb \x01关闭连跳.");
	//PrintHintText(client, "连跳已开启,速度上限 %d", hLimit);
	return Plugin_Handled;
}

public Action Command_Offbhop(int client, int args)
{
	if(!hflag || hMode != 1)
	{
		PrintHintText(client, "管理员未开启连跳功能");
		return Plugin_Handled;
	}

	bBunnyhopEnable[client] = 0;
	PrintToChat(client, "\x04★ \x01连跳已关闭,输入指令 \x05!onrb \x01开启连跳.");
	//PrintHintText(client, "连跳已关闭");
	return Plugin_Handled;
}

public Action OnPlayerRunCmd(int client, int &buttons)
{
	if (!hflag || hMode != 1 || !bBunnyhopEnable[client] || !IsClientInGame(client) || !IsPlayerAlive(client))
		return;

	if (buttons & IN_JUMP)
	{
		if (!(GetEntityFlags(client) & FL_ONGROUND) && !(GetEntityMoveType(client) & MOVETYPE_LADDER))
		{
			if (GetEntProp(client, Prop_Data, "m_nWaterLevel") < 2)
				buttons &= ~IN_JUMP;
		}
	}
}

public void OnGameFrame()
{
	if (!IsServerProcessing() || hMode != 2)
		return;

	for (int i=1 ; i<=MaxClients ; i++)
	{
		if (IsClientInGame(i) && IsPlayerAlive(i) && bCueAllowed[i] && GetEntProp(i, Prop_Data, "m_nWaterLevel") < 1 + iOffset)
		{
			bCueAllowed[i] = false;
			EmitSoundToClient(i, CUESOUND);
		}
	}
}

public void Event_PlayerJumpApex(Event event, const char[] name, bool dontBroadcast)
{
	if (!hMode) return;

	int client=GetClientOfUserId(GetEventInt(event,"userid"));
	if (!IsClientInGame(client) || GetClientTeam(client)!= 2 || IsFakeClient(client) || !IsPlayerAlive(client))
		return;

	if (hMode == 2) bCueAllowed[client] = true;

	if(!hflag || !bBunnyhopEnable[client]) return;
	if ((GetClientButtons(client) & IN_MOVELEFT) || (GetClientButtons(client) & IN_MOVERIGHT))
	{
		if (GetClientButtons(client) & IN_MOVELEFT)
		{
			if (iDirectionCache[client] > -1)
			{
				iDirectionCache[client] = -1;
				return;
			}
			else
				iDirectionCache[client] = -1;
		}
		else if (GetClientButtons(client) & IN_MOVERIGHT)
		{
			if (iDirectionCache[client] < 1)
			{
				iDirectionCache[client] = 1;
				return;
			}
			else
				iDirectionCache[client] = 1;
		}

		float fAngles[3];
		float fLateralVector[3];
		float fForwardVector[3];
		float fNewVel[3];

		GetEntPropVector(client, Prop_Send, "m_angRotation", fAngles);
		GetAngleVectors(fAngles, NULL_VECTOR, fLateralVector, NULL_VECTOR);
		NormalizeVector(fLateralVector, fLateralVector);

		if (GetClientButtons(client) & IN_MOVELEFT) NegateVector(fLateralVector);

		GetEntPropVector(client, Prop_Data, "m_vecVelocity", fForwardVector);
		if (RoundToNearest(GetVectorLength(fForwardVector)) > hLimit)
			return;
		else
			ScaleVector(fLateralVector, GetVectorLength(fLateralVector) * hMultiplier);

		GetEntPropVector(client, Prop_Data, "m_vecAbsVelocity", fNewVel);
		for(int i=0; i<3; i++)
			fNewVel[i] += fLateralVector[i];

		TeleportEntity(client, NULL_VECTOR, NULL_VECTOR,fNewVel);
	}
}
