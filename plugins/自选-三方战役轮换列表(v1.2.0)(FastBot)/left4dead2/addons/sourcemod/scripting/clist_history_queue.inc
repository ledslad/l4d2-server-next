Database g_ProgressDB;
int g_ProgressRun;
char g_ProgressMap[64];
char g_ProgressFirst[64];
char g_ProgressTitle[128];
bool g_ProgressFinished;

void OpenProgress()
{
	char error[256];
	g_ProgressDB = SQLite_UseDatabase("clist_progress", error, sizeof error);
	if (g_ProgressDB == null)
	{
		LogError("clist history database: %s", error);
		return;
	}
	if (!ProgressSQL("PRAGMA journal_mode=WAL") ||
		!ProgressSQL("PRAGMA synchronous=FULL") ||
		!ProgressSQL("CREATE TABLE IF NOT EXISTS clist_events (id INTEGER PRIMARY KEY, run INTEGER NOT NULL, first_map TEXT NOT NULL, title TEXT NOT NULL, chapter TEXT NOT NULL, kind TEXT NOT NULL, reason TEXT NOT NULL, at INTEGER NOT NULL)") ||
		!ProgressSQL("CREATE INDEX IF NOT EXISTS clist_events_campaign ON clist_events(first_map, id)") ||
		(!g_bAttachedDuringMap && !ProgressSQL("INSERT INTO clist_events(run,first_map,title,chapter,kind,reason,at) SELECT CASE WHEN run=0 THEN id ELSE run END,first_map,title,chapter,'interrupted','server_restart',strftime('%s','now') FROM clist_events WHERE id=(SELECT max(id) FROM clist_events) AND kind IN ('entered','chapter','wipe')")))
		delete g_ProgressDB;
}

bool ProgressSQL(const char[] query)
{
	if (SQL_FastQuery(g_ProgressDB, query))
		return true;
	char error[256];
	SQL_GetError(g_ProgressDB, error, sizeof error);
	LogError("clist history write failed: %s", error);
	return false;
}

bool AppendProgress(const char[] kind, const char[] reason)
{
	if (g_ProgressDB == null)
		return false;
	char title[257], firstMap[129], chapter[129], query[768];
	g_ProgressDB.Escape(g_ProgressTitle, title, sizeof title);
	g_ProgressDB.Escape(g_ProgressFirst, firstMap, sizeof firstMap);
	g_ProgressDB.Escape(g_ProgressMap, chapter, sizeof chapter);
	Format(query, sizeof query, "INSERT INTO clist_events(run,first_map,title,chapter,kind,reason,at) VALUES(%d,'%s','%s','%s','%s','%s',%d)",
		g_ProgressRun, firstMap, title, chapter, kind, reason, GetTime());
	DBResultSet result = SQL_Query(g_ProgressDB, query);
	if (result == null)
	{
		char error[256];
		SQL_GetError(g_ProgressDB, error, sizeof error);
		LogError("clist history write failed: %s", error);
		return false;
	}
	if (g_ProgressRun == 0)
		g_ProgressRun = result.InsertId;
	delete result;
	return true;
}

void StopProgress(const char[] kind, const char[] reason)
{
	if (g_ProgressRun != 0 && AppendProgress(kind, reason))
	{
		g_ProgressRun = 0;
		if (StrEqual(kind, "skipped"))
			g_ProgressFinished = true;
	}
}

void RefreshProgressMap()
{
	if (g_sCurrentMission[0] == '\0')
		return;
	char map[64];
	GetCurrentMap(map, sizeof map);
	NormalizeMapName(map, sizeof map);
	if (strcmp(g_ProgressMap, map, false) != 0)
	{
		if (!g_bCurrentCustom || strcmp(g_ProgressFirst, g_sCurrentFirstMap, false) != 0)
			StopProgress("interrupted", "map_change");
		g_ProgressFinished = false;
		strcopy(g_ProgressMap, sizeof g_ProgressMap, map);
	}
	if (!g_bCurrentCustom)
	{
		g_ProgressFirst[0] = '\0';
		return;
	}
	strcopy(g_ProgressFirst, sizeof g_ProgressFirst, g_sCurrentFirstMap);
	for (int i = 0; g_ProgressFirst[i] != '\0'; i++)
		g_ProgressFirst[i] = CharToLower(g_ProgressFirst[i]);
	strcopy(g_ProgressTitle, sizeof g_ProgressTitle, g_sCurrentTitle);
}

char g_LastEnteredMap[64];
int g_LastEnteredRun;
bool g_ResumeProgress;

void RestoreProgressRun()
{
	char firstMap[129], query[512];
	g_ProgressDB.Escape(g_ProgressFirst, firstMap, sizeof firstMap);
	Format(query, sizeof query, "SELECT CASE WHEN run=0 THEN id ELSE run END,kind,chapter FROM clist_events WHERE first_map='%s' ORDER BY id DESC LIMIT 1", firstMap);
	DBResultSet result = SQL_Query(g_ProgressDB, query);
	if (result != null && result.FetchRow())
	{
		char kind[24], savedChapter[64];
		result.FetchString(1, kind, sizeof kind);
		result.FetchString(2, savedChapter, sizeof savedChapter);
		bool resumable = StrEqual(kind, "interrupted");
		if (g_bAttachedDuringMap)
			resumable = resumable || StrEqual(kind, "entered") || StrEqual(kind, "chapter") || StrEqual(kind, "wipe");
		if (resumable && StrEqual(savedChapter, g_ProgressMap, false))
		{
			g_ProgressRun = result.FetchInt(0);
			g_LastEnteredRun = g_ProgressRun;
			strcopy(g_LastEnteredMap, sizeof g_LastEnteredMap, g_ProgressMap);
			if (StrEqual(kind, "interrupted"))
				g_LastEnteredRun = 0;
		}
	}
	delete result;
}

bool EnsureProgressEntry()
{
	if (g_ProgressDB == null || g_ProgressFirst[0] == '\0' || g_ProgressFinished || !HasHumanPlayers())
		return false;
	char current[64];
	GetCurrentMap(current, sizeof current);
	NormalizeMapName(current, sizeof current);
	if (!StrEqual(current, g_ProgressMap, false))
		return false;
	if (g_ProgressRun == 0 && g_ResumeProgress)
	{
		RestoreProgressRun();
		g_ResumeProgress = false;
	}
	if (g_ProgressRun != 0 && g_LastEnteredRun == g_ProgressRun && StrEqual(g_LastEnteredMap, current, false))
		return true;
	if (!AppendProgress("entered", ""))
		return false;
	g_LastEnteredRun = g_ProgressRun;
	strcopy(g_LastEnteredMap, sizeof g_LastEnteredMap, current);
	return true;
}

public void Event_ProgressStarted(Event event, const char[] name, bool dontBroadcast)
{
	if (event == null)
		return;
	int client = GetClientOfUserId(event.GetInt("userid"));
	if (client > 0 && IsClientInGame(client) && !IsFakeClient(client) && GetClientTeam(client) == 2)
		EnsureProgressEntry();
}

public void Event_ProgressActivity(Event event, const char[] name, bool dontBroadcast)
{
	if (event == null || g_ProgressFinished || (g_ProgressRun != 0 && g_LastEnteredRun == g_ProgressRun &&
		StrEqual(g_LastEnteredMap, g_ProgressMap, false)))
		return;
	int player = GetClientOfUserId(event.GetInt("userid"));
	if (player > 0 && IsClientInGame(player) && !IsFakeClient(player) && GetClientTeam(player) == 2)
		EnsureProgressEntry();
}

public void Event_ProgressChapterCompleted(Event event, const char[] name, bool dontBroadcast)
{
	CompleteProgress(false);
}

public void Event_ProgressWipe(Event event, const char[] name, bool dontBroadcast)
{
	if (g_ProgressRun != 0)
		AppendProgress("wipe", "");
}

void CompleteProgress(bool finale)
{
	if (!EnsureProgressEntry() || !AppendProgress(finale ? "completed" : "chapter", ""))
		return;
	if (finale)
	{
		g_ProgressFinished = true;
		g_ProgressRun = 0;
	}
}

int g_QueueRevision;
bool g_QueueArmed;

void RequestQueueSwitch(const char[] map)
{
	ClearResumePoint();
	g_bPaused = false;
	g_bActive = true;
	g_QueueArmed = false;
	SaveQueue();
	ServerCommand("changelevel \"%s\"", map);
}

void WriteQueueJSONString(const char[] source, char[] output, int size)
{
	int pos;
	for (int i = 0; source[i] != '\0' && pos < size - 2; i++)
	{
		if (source[i] == '"' || source[i] == '\\')
			output[pos++] = '\\';
		if (source[i] >= 0 && source[i] < 32)
			output[pos++] = ' ';
		else
			output[pos++] = source[i];
	}
	output[pos] = '\0';
}

void PrintQueueItem(int index, CampaignEntry entry, const char[] map, bool active)
{
	char title[260], mission[130];
	WriteQueueJSONString(entry.title, title, sizeof title);
	WriteQueueJSONString(entry.mission, mission, sizeof mission);
	PrintToServer("MQ_LIST {\"record\":\"item\",\"schema\":1,\"index\":%d,\"active\":%s,\"map\":\"%s\",\"mission\":\"%s\",\"mission_name\":\"%s\",\"chapter_name\":\"%s\",\"official\":false}",
		index, active ? "true" : "false", map, mission, title, map);
}

void QueueState(char[] state, int size)
{
	if (g_bPaused)
		strcopy(state, size, "paused");
	else if (g_QueueArmed)
		strcopy(state, size, "armed");
	else if (g_bHasCurrentCampaign)
		strcopy(state, size, "running");
	else
		strcopy(state, size, "stopped");
}

public Action Command_QueueProtocol(int client, int args)
{
	if (client != 0 || args == 0)
		return Plugin_Handled;
	char action[20], map[128], state[16];
	GetCmdArg(1, action, sizeof action);
	if (args >= 2)
		GetCmdArg(2, map, sizeof map);

	if (StrEqual(action, "status"))
	{
		QueueState(state, sizeof state);
		PrintToServer("[MapQueue] enabled=1 supported=%d state=%s active=%s pending=%d", g_bMapChanger, state,
			g_bHasCurrentCampaign ? g_sTrackedMap : "-", g_Queue.Length);
		PrintToServer("CLIST_REVISION %d", g_QueueRevision);
	}
	else if (StrEqual(action, "list"))
	{
		QueueState(state, sizeof state);
		int active = g_bHasCurrentCampaign ? 1 : 0;
		int count = active + g_Queue.Length;
		PrintToServer("MQ_LIST {\"record\":\"begin\",\"schema\":1,\"state\":\"%s\",\"active_count\":%d,\"pending_count\":%d,\"item_count\":%d}",
			state, active, g_Queue.Length, count);
		if (active)
			PrintQueueItem(0, g_CurrentCampaign, g_sTrackedMap, true);
		CampaignEntry entry;
		for (int i = 0; i < g_Queue.Length; i++)
		{
			g_Queue.GetArray(i, entry);
			PrintQueueItem(i + active, entry, entry.firstMap, false);
		}
		PrintToServer("MQ_LIST {\"record\":\"end\",\"schema\":1,\"item_count\":%d}", count);
		PrintToServer("CLIST_REVISION %d", g_QueueRevision);
	}
	else
	{
		char revision[16];
		GetCmdArg(args, revision, sizeof revision);
		if (StringToInt(revision) != g_QueueRevision)
			PrintToServer("[MapQueue] 队列已变化，请刷新后重试。");
		else if (g_iEditor != 0)
			PrintToServer("[MapQueue] 有管理员正在游戏内编辑，稍后再试。");
		else if (StrEqual(action, "preview"))
            PreviewGeneratedQueue(args);
        else if (StrEqual(action, "applygenerated"))
            ApplyGeneratedQueue(args);
        else
            ApplyQueueCommand(action, map, args);
	}
	return Plugin_Handled;
}

bool ResolveQueuedCampaign(const char[] map, CampaignEntry entry)
{
	ArrayList catalog = new ArrayList(sizeof CampaignEntry);
	BuildCustomCampaignList(catalog, false);
	bool found;
	for (int i = 0; i < catalog.Length; i++)
	{
		catalog.GetArray(i, entry);
		if (StrEqual(entry.firstMap, map, false))
		{
			found = true;
			break;
		}
	}
	delete catalog;
	return found;
}

void ApplyQueueCommand(const char[] action, const char[] map, int args)
{
	CampaignEntry entry;
	if (StrEqual(action, "replace"))
	{
		ArrayList replacement = new ArrayList(sizeof CampaignEntry);
		char code[128];
		for (int index = 2; index < args; index++)
		{
			GetCmdArg(index, code, sizeof code);
			if (!ResolveQueuedCampaign(code, entry) || FindCampaignByMission(replacement, entry.mission) != -1)
			{
				delete replacement;
				PrintToServer("[MapQueue] 战役无效或重复。");
				return;
			}
			replacement.PushArray(entry);
		}
		CopyCampaignList(replacement, g_Queue);
		delete replacement;
		g_bHasList = true;
		if (g_Queue.Length == 0)
		{
			g_bActive = false;
			g_QueueArmed = false;
			ClearMapChangerNextMap();
		}
		SaveQueue();
		if (g_bActive && !g_bPaused)
			ApplyQueueNextMap();
		PrintToServer("[MapQueue] 待播放列表已保存。");
	}
	else if (StrEqual(action, "add") || StrEqual(action, "addfront"))
	{
		if (!ResolveQueuedCampaign(map, entry) || FindCampaignByMission(g_Queue, entry.mission) != -1)
		{
			PrintToServer("[MapQueue] 请选择已安装且尚未加入列表的三方战役首关。");
			return;
		}
		bool front = StrEqual(action, "addfront");
		g_Queue.PushArray(entry);
		if (front)
		{
			for (int i = g_Queue.Length - 1; i > 0; i--)
				g_Queue.SwapAt(i, i - 1);
		}
		g_bHasList = true;
		SaveQueue();
		if (g_bActive && !g_bPaused)
			ApplyQueueNextMap();
		PrintToServer("[MapQueue] 已添加 1 个地图到队%s。", front ? "首" : "尾");
	}
	else if (StrEqual(action, "remove"))
	{
		for (int i = 0; i < g_Queue.Length; i++)
		{
			g_Queue.GetArray(i, entry);
			if (!StrEqual(entry.firstMap, map, false))
				continue;
			g_Queue.Erase(i);
			SaveQueue();
			if (g_bActive && !g_bPaused)
			{
				ClearMapChangerNextMap();
				ApplyQueueNextMap();
			}
			PrintToServer("[MapQueue] 已删除地图 %s 的全部 1 个待执行项。", map);
			return;
		}
		PrintToServer("[MapQueue] 待播放列表中没有该地图。");
	}
	else if (StrEqual(action, "pause"))
	{
		CaptureCurrentResumePoint();
		g_bPaused = true;
		g_QueueArmed = false;
		SaveQueue();
		ClearMapChangerNextMap();
		PrintToServer("[MapQueue] 队列已暂停；后续待办已保留。");
	}
	else if (StrEqual(action, "clear"))
	{
		g_Queue.Clear();
		g_bHasList = false;
		g_bActive = false;
		g_bPaused = false;
		g_QueueArmed = false;
		ClearResumePoint();
		ClearTrackedCampaign();
		SaveQueue();
		ClearMapChangerNextMap();
		PrintToServer("[MapQueue] 已清空地图待办并停止执行。");
	}
	else if (StrEqual(action, "run") && g_bPaused && g_sResumeMap[0] != '\0' && IsMapValidEx(g_sResumeMap))
	{
		g_ResumeProgress = true;
		char resume[64], current[64];
		strcopy(resume, sizeof resume, g_sResumeMap);
		GetCurrentMap(current, sizeof current);
		if (!StrEqual(resume, current, false))
		{
			PrintToServer("[MapQueue] 队列已启动，正在切换至 %s。", resume);
			RequestQueueSwitch(resume);
		}
		else
		{
			ClearResumePoint();
			g_bPaused = false;
			g_bActive = true;
			SaveQueue();
			ApplyQueueNextMap();
			PrintToServer("[MapQueue] 队列已恢复，当前战役通关后将继续下一项。");
		}
	}
	else if (StrEqual(action, "skip") && g_bHasCurrentCampaign && g_Queue.Length == 0)
	{
		char skipped[64];
		strcopy(skipped, sizeof skipped, g_sTrackedMap);
		StopProgress("skipped", "admin");
		ClearTrackedCampaign();
		ClearResumePoint();
		g_bActive = false;
		g_bPaused = false;
		g_QueueArmed = false;
		g_bHasList = false;
		SaveQueue();
		ClearMapChangerNextMap();
		PrintToServer("[MapQueue] 已跳过 %s。", skipped);
	}
	else if ((StrEqual(action, "run") || StrEqual(action, "runafter") || StrEqual(action, "skip")) && g_Queue.Length > 0 && g_bMapChanger)
	{
		g_Queue.GetArray(0, entry);
		if (!IsMapValidEx(entry.firstMap))
		{
			PrintToServer("[MapQueue] 下一张地图当前不可用。");
			return;
		}
		if (StrEqual(action, "runafter"))
		{
			g_bActive = true;
			g_bPaused = false;
			g_QueueArmed = true;
			SaveQueue();
			ApplyQueueNextMap();
			PrintToServer("[MapQueue] 队列已等待，将在当前战役通关后执行。");
		}
		else if (StrEqual(action, "skip") && g_bHasCurrentCampaign)
		{
			StopProgress("skipped", "admin");
			g_bCurrentCompleted = true;
			PrintToServer("[MapQueue] 已跳过 %s，正在切换至 %s。", g_sTrackedMap, entry.firstMap);
			RequestQueueSwitch(entry.firstMap);
		}
		else if (StrEqual(action, "run"))
		{
			StopProgress("interrupted", "map_change");
			PrintToServer("[MapQueue] 队列已启动，正在切换至 %s。", entry.firstMap);
			RequestQueueSwitch(entry.firstMap);
		}
		else
			PrintToServer("[MapQueue] 没有可以跳过的战役。");
	}
	else
		PrintToServer("[MapQueue] 当前无法执行队列操作。");
}

// A preview is transient, expires after five minutes, and is bound to a queue revision.
ArrayList g_GeneratedQueue;
int g_GeneratedToken;
int g_GeneratedRevision;
int g_GeneratedAt;

void PreviewGeneratedQueue(int args)
{
    char scope[24], order[24];
    GetCmdArg(2, scope, sizeof scope);
    GetCmdArg(3, order, sizeof order);
    if (args != 4 || (!StrEqual(scope, "all") && !StrEqual(scope, "unfinished")) ||
        (!StrEqual(order, "name") && !StrEqual(order, "random")))
    {
        PrintToServer("[MapQueue] 生成参数无效。");
        return;
    }
    if (StrEqual(scope, "unfinished") && g_ProgressDB == null)
    {
        PrintToServer("[MapQueue] 游玩记录不可用，无法筛选未通关战役。");
        return;
    }
    StringMap completed = new StringMap();
    if (StrEqual(scope, "unfinished"))
    {
        DBResultSet won = SQL_Query(g_ProgressDB, "SELECT DISTINCT lower(first_map) FROM clist_events WHERE kind='completed'");
        if (won == null)
        {
            delete completed;
            PrintToServer("[MapQueue] 读取通关记录失败。");
            return;
        }
        char code[64];
        while (won.FetchRow()) { won.FetchString(0, code, sizeof code); completed.SetValue(code, 1); }
        delete won;
    }
    RefreshCurrentCampaign();
    ArrayList candidate = new ArrayList(sizeof CampaignEntry);
    BuildCustomCampaignList(candidate, true);
    CampaignEntry entry;
    StringMap seen = new StringMap();
    for (int i = candidate.Length-1; i >= 0; i--)
    {
        candidate.GetArray(i, entry);
        int value;
        if (completed.GetValue(entry.firstMap, value) || seen.GetValue(entry.firstMap, value)) candidate.Erase(i);
        else seen.SetValue(entry.firstMap, 1);
    }
    delete seen;
    delete completed;
    if (StrEqual(order, "random"))
        for (int i = candidate.Length-1; i > 0; i--) candidate.SwapAt(i, GetRandomInt(0, i));
    delete g_GeneratedQueue;
    g_GeneratedQueue = candidate;
    g_GeneratedToken = GetRandomInt(1, 2147483646);
    g_GeneratedRevision = g_QueueRevision;
    g_GeneratedAt = GetTime();
    PrintToServer("CLIST_PREVIEW %d %d", g_GeneratedToken, g_GeneratedRevision);
    PrintToServer("MQ_LIST {\"record\":\"begin\",\"schema\":1,\"state\":\"stopped\",\"active_count\":0,\"pending_count\":%d,\"item_count\":%d}", candidate.Length, candidate.Length);
    for (int i = 0; i < candidate.Length; i++) { candidate.GetArray(i, entry); PrintQueueItem(i, entry, entry.firstMap, false); }
    PrintToServer("MQ_LIST {\"record\":\"end\",\"schema\":1,\"item_count\":%d}", candidate.Length);
}

void ApplyGeneratedQueue(int args)
{
    char token[24], mode[16];
    GetCmdArg(2, token, sizeof token);
    GetCmdArg(3, mode, sizeof mode);
    if (args != 4 || (!StrEqual(mode, "append") && !StrEqual(mode, "replace")))
    { PrintToServer("[MapQueue] 生成参数无效。"); return; }
    if (g_GeneratedQueue == null || StringToInt(token) != g_GeneratedToken || g_GeneratedRevision != g_QueueRevision || GetTime()-g_GeneratedAt > 300)
    { PrintToServer("[MapQueue] 生成预览已过期，请重新预览。"); return; }
    ArrayList replacement = new ArrayList(sizeof CampaignEntry);
    if (StrEqual(mode, "append")) CopyCampaignList(g_Queue, replacement);
    CampaignEntry entry, resolved;
    RefreshCurrentCampaign();
    ArrayList catalog = new ArrayList(sizeof CampaignEntry);
    BuildCustomCampaignList(catalog, false);
    for (int i = 0; i < g_GeneratedQueue.Length; i++)
    {
        g_GeneratedQueue.GetArray(i, entry);
        int index = FindCampaignByMission(catalog, entry.mission);
        if (index != -1) catalog.GetArray(index, resolved);
        if (index == -1 || !StrEqual(resolved.firstMap, entry.firstMap, false) || StrEqual(entry.mission, g_sCurrentMission, false))
        { delete catalog; delete replacement; PrintToServer("[MapQueue] 地图目录或当前战役已变化，请重新预览。"); return; }
        if (FindCampaignByMission(replacement, entry.mission) == -1) replacement.PushArray(entry);
    }
    delete catalog;
    CopyCampaignList(replacement, g_Queue);
    delete replacement;
    delete g_GeneratedQueue;
    g_GeneratedToken = 0;
    g_bHasList = true;
    SaveQueue();
    if (g_bActive && !g_bPaused) { ClearMapChangerNextMap(); ApplyQueueNextMap(); }
    PrintToServer("[MapQueue] 待播放列表已保存。");
}
