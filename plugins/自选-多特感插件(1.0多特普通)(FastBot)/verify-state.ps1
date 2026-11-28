$ErrorActionPreference = 'Stop'
$source = Get-Content -Raw -Encoding UTF8 (Join-Path $PSScriptRoot 'left4dead2/addons/sourcemod/scripting/specialspawner.sp')
function Extract([string] $signature) {
    $start=$source.IndexOf($signature)
    if($start -lt 0) { throw "Missing implementation: $signature" }
    $open=$source.IndexOf('{',$start)
    $depth=0
    for($i=$open;$i -lt $source.Length;$i++) {
        if($source[$i] -eq '{') { $depth++ }
        if($source[$i] -eq '}') { $depth--; if($depth -eq 0) { return $source.Substring($start,$i-$start+1) } }
    }
    throw 'Unterminated function'
}
$implementation = @(
    (Extract 'public void OnMapStart('), (Extract 'public void OnMapEnd('), (Extract 'public void OnPluginEnd('),
    (Extract 'void StartPollTimer('), (Extract 'void ScheduleRecalculate('), (Extract 'Action Timer_Recalculate('),
    (Extract 'Action Timer_Poll('), (Extract 'int SpecialLimitForSurvivors('),
    (Extract 'void RecalculateSpecialLimit('), (Extract 'void ReadClassLimits('),
    (Extract 'int ClampInt('), (Extract 'public void OnConfigsExecuted(')
) -join "`n"
$implementation=$implementation.Replace('public void ','static void ').Replace('void StartPollTimer(', 'static void StartPollTimer(').Replace('void ScheduleRecalculate(', 'static void ScheduleRecalculate(').Replace('Action Timer_', 'static Action Timer_').Replace('int SpecialLimitForSurvivors(', 'static int SpecialLimitForSurvivors(')
$implementation=$implementation.Replace('delete g_hRecalcTimer;', 'Close(ref g_hRecalcTimer);').Replace('delete g_hPollTimer;', 'Close(ref g_hPollTimer);')
$implementation=$implementation.Replace('void RecalculateSpecialLimit(', 'static void RecalculateSpecialLimit(').Replace('void ReadClassLimits(', 'static void ReadClassLimits(').Replace('int ClampInt(', 'static int ClampInt(')
$implementation=$implementation.Replace('int limits[SI_CLASS_COUNT]', 'int[] limits').Replace('int classLimits[SI_CLASS_COUNT];', 'int[] classLimits = new int[SI_CLASS_COUNT];').Replace('int survivors;', 'int survivors = 0;').Replace('float(MaxClients)', '(float)MaxClients')
$implementation=[regex]::Replace($implementation,'(?<![\w.])(\d+\.\d+)(?![\w.])','${1}f')
$code=@"
using System;
using System.Collections.Generic;
public class SpecialStateTests {
    enum Action { Plugin_Stop, Plugin_Continue }
    const Action Plugin_Stop=Action.Plugin_Stop, Plugin_Continue=Action.Plugin_Continue;
    const int TIMER_REPEAT=1, TIMER_FLAG_NO_MAPCHANGE=2, _=0;
    class Handle { public bool alive=true; public int flags; public Func<Handle,Action> callback; }
    static Handle g_hRecalcTimer,g_hPollTimer;
    static bool g_bMapActive;
    const int SI_CLASS_COUNT=6,MaxClients=10;
    enum ConVarBound { ConVarBound_Upper }
    const ConVarBound ConVarBound_Upper=ConVarBound.ConVarBound_Upper;
    class ConVar {
        int value; public int writes;
        public ConVar(int n) { value=n; }
        public int IntValue { get { return value; } set { this.value=value; writes++; } }
        public void SetBounds(ConVarBound bound,bool enabled,float n) {}
    }
    static ConVar g_cvBaseLimit=new ConVar(4),g_cvExtraLimit=new ConVar(1),g_cvExtraSize=new ConVar(2);
    static ConVar g_cvMaxPlayerZombies=new ConVar(4),g_cvMinionLimit=new ConVar(4),g_cvSurvivalMaxSpecials=new ConVar(4);
    static ConVar[] g_cvClassLimits={new ConVar(1),new ConVar(1),new ConVar(1),new ConVar(1),new ConVar(1),new ConVar(1)};
    static int[] g_iClassLimits=new int[SI_CLASS_COUNT];
    static int g_iSpecialLimit=4,g_iSurvivorCount,recalculations,checks,population,audits;
    static List<Handle> timers=new List<Handle>();
    static Handle CreateTimer(float seconds,Func<Handle,Action> callback,int data=0,int flags=0) {
        Handle h=new Handle { flags=flags,callback=callback }; timers.Add(h); return h;
    }
    static void Close(ref Handle h) {
        if(h==null) return;
        if(!h.alive) throw new Exception("Invalid timer handle");
        h.alive=false; h=null;
    }
    static bool IsClientInGame(int i) { return i<=population; }
    static int GetClientTeam(int i) { return 2; }
    static void UpdateRushPenalty() { recalculations++; }
    static void AuditCapacity(int survivors,int limit,int[] caps) { audits++; }
    static void EndMap() {
        foreach(Handle h in timers) if((h.flags&TIMER_FLAG_NO_MAPCHANGE)!=0) h.alive=false;
        OnMapEnd();
    }
    static int Active() { int n=0; foreach(Handle h in timers) if(h.alive) n++; return n; }
    static void Fire(Handle h) { if(!h.alive) throw new Exception("Firing closed timer"); if(h.callback(h)==Plugin_Stop) h.alive=false; }
    static void Expect(bool yes) { checks++; if(!yes) throw new Exception("State/tier invariant failed"); }
$implementation
    public static int Run() {
        int[] expected={4,4,4,4,5,5,6,6,7,7};
        for(int n=1;n<=10;n++) Expect(SpecialLimitForSurvivors(n,4,1,2)==expected[n-1]);
        Expect(SpecialLimitForSurvivors(6,4,1,2)==5);
        Expect(SpecialLimitForSurvivors(7,4,1,3)==5);
        Expect(SpecialLimitForSurvivors(8,4,1,3)==6);
        OnMapStart(); Expect(g_iSurvivorCount==population); Handle poll=g_hPollTimer; StartPollTimer(); Expect(poll==g_hPollTimer); Expect(Active()==1);
        ScheduleRecalculate(); Handle first=g_hRecalcTimer; ScheduleRecalculate(); Expect(!first.alive); Expect(Active()==2);
        Fire(g_hRecalcTimer); Expect(g_hRecalcTimer==null); Expect(Active()==1);
        ScheduleRecalculate(); EndMap(); Expect(Active()==0); Expect(g_hPollTimer==null && g_hRecalcTimer==null);
        ScheduleRecalculate(); Expect(Active()==0);
        for(int map=0;map<8;map++) {
            OnMapStart(); Expect(g_hPollTimer!=null && g_hPollTimer.alive); Expect(Active()==1);
            int before=recalculations; Fire(g_hPollTimer); Expect(recalculations==before+1);
            ScheduleRecalculate(); Fire(g_hRecalcTimer); ScheduleRecalculate();
            EndMap(); Expect(Active()==0); ScheduleRecalculate(); Expect(Active()==0);
        }
        OnMapStart();
        population=6; Fire(g_hPollTimer); Expect(g_iSpecialLimit==5); Expect(g_cvMaxPlayerZombies.IntValue==5 && g_cvMinionLimit.IntValue==5 && g_cvSurvivalMaxSpecials.IntValue==5);
        g_cvClassLimits[0].IntValue=2; g_cvClassLimits[5].IntValue=2;
        int beforeAudit=audits;
        for(int n=0;n<12;n++) { Fire(g_hPollTimer); Expect(g_cvClassLimits[0].IntValue==2 && g_cvClassLimits[5].IntValue==2); }
        Expect(audits==beforeAudit+1);
        Expect(g_cvClassLimits[0].writes==1 && g_cvClassLimits[5].writes==1);
        for(int n=1;n<5;n++) Expect(g_cvClassLimits[n].writes==0 && g_cvClassLimits[n].IntValue==1);
        population=10; OnConfigsExecuted(); Expect(g_iSpecialLimit==7); Expect(g_cvClassLimits[0].IntValue==2 && g_cvClassLimits[5].IntValue==2);
        EndMap(); OnMapStart(); Expect(g_cvClassLimits[0].IntValue==2 && g_cvClassLimits[5].IntValue==2);
        g_cvClassLimits[1].IntValue=0; ScheduleRecalculate(); Fire(g_hRecalcTimer); Expect(g_cvClassLimits[1].IntValue==0 && g_iClassLimits[1]==0);
        population=4; Fire(g_hPollTimer); Expect(g_iSpecialLimit==4); Expect(g_cvClassLimits[0].IntValue==2 && g_cvClassLimits[5].IntValue==2);
        for(int i=0;i<SI_CLASS_COUNT;i++) g_cvClassLimits[i].IntValue=1;
        population=10; OnConfigsExecuted(); Expect(g_iSpecialLimit==7);
        for(int i=0;i<SI_CLASS_COUNT;i++) Expect(g_cvClassLimits[i].IntValue==1);
        OnPluginEnd(); Expect(Active()==0);
        return checks;
    }
}
"@
Add-Type -TypeDefinition $code
$checks=[SpecialStateTests]::Run()
"Special Spawner: $checks tier, timer lifecycle and native class configuration checks passed with simulated engine timers/convars."
