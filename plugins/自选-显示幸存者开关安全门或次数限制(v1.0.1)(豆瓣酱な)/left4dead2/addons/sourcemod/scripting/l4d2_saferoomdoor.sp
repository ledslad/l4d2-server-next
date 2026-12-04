/*
 *	
 *	1:封禁函数少写了个非必要函数,但是某些时候可能需要,所有加上了.
 *
 *	v1.0.0
 *
 *	1:适配了下使用数据库封禁插件,如果没有安装则使用自带的方法.
 *
 *	v1.0.1
 *
 *	1:修复BanPlayers函数少写了一个flags导致编译报错的问题.
 *
 */

#pragma semicolon 1
//強制1.7以後的新語法
#pragma newdecls required
#include <sourcemod>
#include <sdktools>

// Each player's door count expires 180 seconds after their latest door action.
#define PLUGIN_VERSION	"1.0.3"
#define DOOR_COUNT_RESET_SECONDS 180.0

char clientName[32];

int l4d2_dooropen_kick[MAXPLAYERS+1];

ConVar EnableHandle_a, EnableHandle_b, EnableHandle_c, EnableHandle_d, EnableHandle_e, EnableHandle_f;

int g_EnableHandle_a, g_EnableHandle_b, g_EnableHandle_c, g_EnableHandle_e;

float g_EnableHandle_d, g_EnableHandle_f;

float g_fDoorDelayTimes[MAXPLAYERS + 1];

Handle g_hDoorCountResetTimer[MAXPLAYERS + 1];

public Plugin myinfo =  
{
	name = "l4d2_saferoomdoor",
	author = "豆瓣酱な",
	description = "防止玩家玩安全门",
	version = PLUGIN_VERSION,
	url = "N/A"
};

public void OnPluginStart()
{
	EnableHandle_a	= CreateConVar("l4d2_enabled_safeRoomDoor_a", "1", "启用幸存者开关安全门提示+开关安全门次数限制? 0=禁用, 1=启用, 2=禁用限制,只显示幸存者开关安全门.", FCVAR_NOTIFY);
	EnableHandle_b	= CreateConVar("l4d2_enabled_safeRoomDoor_b", "1", "设置玩门超过次数后的处理方式. 1=处死, 2=踢出, 3=封禁(由于盗版没有唯一的64位ID所以使用永久封禁是无效的).", FCVAR_NOTIFY);
	EnableHandle_c	= CreateConVar("l4d2_enabled_safeRoomDoor_c", "5", "设置玩门达到次数的封禁时间/分钟. 0=永久封禁(删除文件  banned_user.cfg  里的对应玩家ID然后重启服务器即可解封).", FCVAR_NOTIFY);
	EnableHandle_d	= CreateConVar("l4d2_enabled_safeRoomDoor_d", "1", "设置开局时延迟多久提示玩门的后果(秒).(必须大于1)", FCVAR_NOTIFY);
	EnableHandle_e	= CreateConVar("l4d2_enabled_safeRoomDoor_e", "5", "设置每个章节幸存者开关安全门的次数.", FCVAR_NOTIFY);
	EnableHandle_f	= CreateConVar("l4d2_enabled_safeRoomDoor_f", "2.0", "设置每次开关安全门后的冷却时间(秒).", FCVAR_NOTIFY);
	
	EnableHandle_a.AddChangeHook(CVARDoorChanged);
	EnableHandle_b.AddChangeHook(CVARDoorChanged);
	EnableHandle_c.AddChangeHook(CVARDoorChanged);
	EnableHandle_d.AddChangeHook(CVARDoorChanged);
	EnableHandle_e.AddChangeHook(CVARDoorChanged);
	EnableHandle_f.AddChangeHook(CVARDoorChanged);
	
	HookEvent("door_open", Event_DoorOpen);//打开安全门.
	HookEvent("door_close", Event_DoorClose);//关上安全门.
	
	HookEvent("door_open", Event_DoorAction, EventHookMode_Pre);
	HookEvent("door_close", Event_DoorAction, EventHookMode_Pre);
	HookEvent("round_start", Event_RoundStart, EventHookMode_PostNoCopy);
	
	AddCommandListener(DoorIntercept, "choose_opendoor");
	AddCommandListener(DoorIntercept, "choose_closedoor");
	
	AutoExecConfig(true, "l4d2_saferoomdoor");//生成指定文件名的CFG.
}

public void OnMapStart()
{
	l4d2_DoorGetCvars();
	ResetAllDoorState();
}

public void OnMapEnd()
{
	ResetAllDoorState();
}

public void Event_RoundStart(Event event, const char[] name, bool dontBroadcast)
{
	// A campaign wipe restarts the round without reconnecting players.
	ResetAllDoorState();
}

void ResetAllDoorState()
{
	for (int client = 1; client <= MaxClients; client++)
	{
		ResetDoorCount(client);
		g_fDoorDelayTimes[client] = 0.0;
	}
}

public void OnClientDisconnect(int client)
{
	if (client < 1 || client > MaxClients)
		return;

	delete g_hDoorCountResetTimer[client];
	l4d2_dooropen_kick[client] = 0;
	g_fDoorDelayTimes[client] = 0.0;
}

public void CVARDoorChanged(ConVar convar, const char[] oldValue, const char[] newValue)
{
	l4d2_DoorGetCvars();
}

void l4d2_DoorGetCvars()
{
	g_EnableHandle_a = EnableHandle_a.IntValue;
	g_EnableHandle_b = EnableHandle_b.IntValue;
	g_EnableHandle_c = EnableHandle_c.IntValue;
	g_EnableHandle_d = EnableHandle_d.FloatValue;
	g_EnableHandle_e = EnableHandle_e.IntValue;
	g_EnableHandle_f = EnableHandle_f.FloatValue;
}

public Action DoorIntercept(int client, const char[] command, int args)
{
	if(client == 0 || !IsClientInGame(client) || IsFakeClient(client) || GetClientTeam(client) != 2 || !IsPlayerAlive(client))
		return Plugin_Continue;
	
	if(GetEngineTime() - g_fDoorDelayTimes[client] < g_EnableHandle_f)
	{
		return Plugin_Handled;
	}
	return Plugin_Continue;	
}

public void Event_DoorAction(Event event, const char[] name, bool dontBroadcast)
{
	if(!event.GetBool("checkpoint"))
		return;

	int client = GetClientOfUserId(event.GetInt("userid"));
	if(client <= 0 || client > MaxClients || !IsClientInGame(client) || IsFakeClient(client) || GetClientTeam(client) != 2 || !IsPlayerAlive(client))
		return;

	if(GetEngineTime() - g_fDoorDelayTimes[client] >= g_EnableHandle_f)
		g_fDoorDelayTimes[client] = GetEngineTime();
}

//玩家连接成功.
public void OnClientPostAdminCheck(int client)
{
	if(IsFakeClient(client))
		return;
		
	if(g_EnableHandle_a == 0)
		return;
		
	if(g_EnableHandle_a == 1)
	{
		l4d2_dooropen_kick[client] = 0;//开局时重置幸存者开关安全门次数.
		CreateTimer(g_EnableHandle_d, l4d2_EnableHandle, GetClientUserId(client), TIMER_FLAG_NO_MAPCHANGE);//显示玩门的处罚方式.
	}
}

public Action l4d2_EnableHandle(Handle timer, any client) 
{
	if ((client = GetClientOfUserId(client)) && IsClientInGame(client) && !IsFakeClient(client))
	{
		if (GetClientTeam(client) == 3)
			return Plugin_Continue;
		
		switch(g_EnableHandle_b)
		{
			case 1:
			{
				PrintToChat(client, "\x04[提示]\x05玩门达到\x03%d\x05次将被处死.", g_EnableHandle_e);//聊天窗提示.
			}
			case 2:
			{
				PrintToChat(client, "\x04[提示]\x05玩门达到\x03%d\x05次将被踢出.", g_EnableHandle_e);//聊天窗提示.
			}
			case 3:
			{
				if (g_EnableHandle_c <= 0)
					PrintToChat(client, "\x04[提示]\x05玩门达到\x03%d\x05次将被永久封禁.", g_EnableHandle_e);//聊天窗提示.
				else
					PrintToChat(client, "\x04[提示]\x05玩门达到\x03%d\x05次将被封禁\x03%d\x05分钟.", g_EnableHandle_e, g_EnableHandle_c);//聊天窗提示.
			}
		}
	}
	return Plugin_Continue;
}

//打开安全门.
public void Event_DoorOpen(Event event, const char[] name, bool dontBroadcast)
{
	if(g_EnableHandle_a == 0)
		return;
	
	int client = GetClientOfUserId(event.GetInt("userid"));
	
	if(IsValidClient(client))
	{
		GetTrueName(client, clientName);
		if (GetEventBool(event, "checkpoint"))
		{
			if(IsFakeClient(client))
			{
				PrintToChatAll("\x04[提示]\x03%s\x05打开了安全门.", clientName);//聊天窗提示.
			}
			else
			{
				switch(g_EnableHandle_a)
				{
					case 1:
					{
						l4d2_dooropen_kick[client]++;
						ArmDoorCountResetTimer(client);
						if (l4d2_dooropen_kick[client] > g_EnableHandle_e)
						{
							switch(g_EnableHandle_b)
							{
								case 1:
								{
									ForcePlayerSuicide(client);
									PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被处死.", clientName, g_EnableHandle_e);//聊天窗提示.
								}
								case 2:
								{
									KickClient(client, "[提示]服务器自动踢出玩门达到 %d 次的玩家", g_EnableHandle_e);
									PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被踢出.", clientName, g_EnableHandle_e);//聊天窗提示.
								}
								case 3:
								{
									if (g_EnableHandle_c <= 0)
									{
										BanClient(client, g_EnableHandle_c, BANFLAG_AUTO, "服务器自动封禁玩门的玩家", "服务器自动永久封禁玩门的玩家", "sm_ban", client);
										//BanClient(client, g_EnableHandle_c, BANFLAG_AUTO|BANFLAG_NOKICK, "服务器自动封禁玩门的玩家", "服务器自动永久封禁玩门的玩家", "sm_ban");
										PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被永久封禁.", clientName, g_EnableHandle_e);//聊天窗提示.
									}
									else
									{
										BanClient(client, g_EnableHandle_c, BANFLAG_AUTO, "服务器自动封禁玩门的玩家", "服务器自动临时封禁玩门的玩家", "sm_ban", client);
										//BanClient(client, g_EnableHandle_c, BANFLAG_AUTO|BANFLAG_NOKICK, "服务器自动封禁玩门的玩家", "服务器自动临时封禁玩门的玩家", "sm_ban");
										PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被封禁\x03%d\x05分钟.", clientName, g_EnableHandle_e, g_EnableHandle_c);//聊天窗提示.
									}
								}
							}
							ResetDoorCount(client);
						}
						else
							PrintToChatAll("\x04[提示]\x03%s\x05打开了安全门\x04(\x03%d\x05/\x03%d\x04)\x05.", clientName, g_EnableHandle_e - l4d2_dooropen_kick[client], g_EnableHandle_e);//聊天窗提示.
					}
					case 2:
					{
						PrintToChatAll("\x04[提示]\x03%s\x05打开了安全门.", clientName);//聊天窗提示.
					}
				}
			}
		}
	}
}

//关上安全门.
public void Event_DoorClose(Event event, const char[] name, bool dontBroadcast)
{
	if(g_EnableHandle_a == 0)
		return;
	
	int client = GetClientOfUserId(event.GetInt("userid"));
	
	if(IsValidClient(client))
	{
		GetTrueName(client, clientName);
		if (GetEventBool(event, "checkpoint"))
		{
			if(IsFakeClient(client))
			{
				PrintToChatAll("\x04[提示]\x03%s\x05关上了安全门.", clientName);//聊天窗提示.
			}
			else
			{
				switch(g_EnableHandle_a)
				{
					case 1:
					{
						l4d2_dooropen_kick[client]++;
						ArmDoorCountResetTimer(client);
						if (l4d2_dooropen_kick[client] > g_EnableHandle_e)
						{
							switch(g_EnableHandle_b)
							{
								case 1:
								{
									ForcePlayerSuicide(client);
									PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被处死.", clientName, g_EnableHandle_e);//聊天窗提示.
								}
								case 2:
								{
									KickClient(client, "[提示]服务器自动踢出玩门达到 %d 次的玩家", g_EnableHandle_e);
									PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被踢出.", clientName, g_EnableHandle_e);//聊天窗提示.
								}
								case 3:
								{
									if (g_EnableHandle_c <= 0)
									{
										BanClient(client, g_EnableHandle_c, BANFLAG_AUTO, "服务器自动封禁玩门的玩家", "服务器自动永久封禁玩门的玩家", "sm_ban", client);
										//BanClient(client, g_EnableHandle_c, BANFLAG_AUTO|BANFLAG_NOKICK, "服务器自动封禁玩门的玩家", "服务器自动永久封禁玩门的玩家", "sm_ban");
										PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被永久封禁.", clientName, g_EnableHandle_e);//聊天窗提示.
									}
									else
									{
										BanClient(client, g_EnableHandle_c, BANFLAG_AUTO, "服务器自动封禁玩门的玩家", "服务器自动临时封禁玩门的玩家", "sm_ban", client);
										//BanClient(client, g_EnableHandle_c, BANFLAG_AUTO|BANFLAG_NOKICK, "服务器自动封禁玩门的玩家", "服务器自动临时封禁玩门的玩家", "sm_ban");
										PrintToChatAll("\x04[提示]\x03%s\x05玩门达到限制\x03%d\x05次而被封禁\x03%d\x05分钟.", clientName, g_EnableHandle_e, g_EnableHandle_c);//聊天窗提示.
									}
								}
							}
							ResetDoorCount(client);
						}
						else
							PrintToChatAll("\x04[提示]\x03%s\x05关上了安全门\x04(\x03%d\x05/\x03%d\x04)\x05.", clientName, g_EnableHandle_e - l4d2_dooropen_kick[client], g_EnableHandle_e);//聊天窗提示.
					}
					case 2:
					{
						PrintToChatAll("\x04[提示]\x03%s\x05关上了安全门.", clientName);//聊天窗提示.
					}
				}
			}
		}
	}
}

void ArmDoorCountResetTimer(int client)
{
	if (client < 1 || client > MaxClients)
		return;

	delete g_hDoorCountResetTimer[client];
	g_hDoorCountResetTimer[client] = CreateTimer(DOOR_COUNT_RESET_SECONDS, Timer_ResetDoorCount, GetClientUserId(client));
}

public Action Timer_ResetDoorCount(Handle timer, any userid)
{
	int client = GetClientOfUserId(userid);
	if (client > 0 && client <= MaxClients)
	{
		g_hDoorCountResetTimer[client] = null;
		l4d2_dooropen_kick[client] = 0;
	}
	return Plugin_Stop;
}

void ResetDoorCount(int client)
{
	if (client < 1 || client > MaxClients)
		return;

	delete g_hDoorCountResetTimer[client];
	l4d2_dooropen_kick[client] = 0;
}

bool IsValidClient(int client)
{
	return (client > 0 && client <= MaxClients && IsClientInGame(client) && GetClientTeam(client) == 2);
}

void GetTrueName(int bot, char[] savename)
{
	int tbot = IsClientIdle(bot);
	
	if(tbot != 0)
	{
		Format(savename, 32, "★闲置:%N★", tbot);
	}
	else
	{
		GetClientName(bot, savename, 32);
	}
}

int IsClientIdle(int bot)
{
	if(IsClientInGame(bot) && GetClientTeam(bot) == 2 && IsFakeClient(bot))
	{
		char sNetClass[12];
		GetEntityNetClass(bot, sNetClass, sizeof(sNetClass));

		if(strcmp(sNetClass, "SurvivorBot") == 0)
		{
			int client = GetClientOfUserId(GetEntProp(bot, Prop_Send, "m_humanSpectatorUserID"));			
			if(client > 0 && IsClientInGame(client))
			{
				return client;
			}
		}
	}
	return 0;
}
