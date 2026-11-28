$ErrorActionPreference = 'Stop'
$source = Get-Content -Raw -Encoding UTF8 (Join-Path $PSScriptRoot 'left4dead2/addons/sourcemod/scripting/l4d_both_fixUpgradePack.sp')
function Extract([string] $signature) {
    $start=$source.IndexOf($signature)
    if($start -lt 0) { throw "Missing implementation: $signature" }
    $open=$source.IndexOf('{',$start); $depth=0
    for($i=$open;$i -lt $source.Length;$i++) {
        if($source[$i] -eq '{') { $depth++ }
        if($source[$i] -eq '}') { $depth--; if($depth -eq 0) { return $source.Substring($start,$i-$start+1) } }
    }
    throw 'Unterminated function'
}
$signatures=@('Action OnUpgradeUse(', 'void OnUpgradeUsePost(', 'void RefreshUsedMask(', 'void CheckPackNextFrame(', 'void CheckKillPackage(', 'void MoveUsedUpgrades(', 'void ApplyAmmoMultiplier(', 'bool isPlayerSurvivor(', 'bool isPlayerAliveSurvivor(', 'bool IsValidEntityIndex(', 'bool IsTrackedPack(', 'public void OnEntityDestroyed(', 'public void OnMapEnd(', 'public void OnPluginEnd(')
$implementation=($signatures | ForEach-Object { Extract $_ }) -join "`n"
$implementation=$implementation.Replace('public void ', 'static void ')
$implementation=[regex]::Replace($implementation,'(?m)^(Action|void|bool) ','static $1 ')
$implementation=[regex]::Replace($implementation,'\bref\b','entRef')
$implementation=$implementation.Replace('int usedCharacters, pendingCharacters;', 'int usedCharacters = 0, pendingCharacters = 0;').Replace('int survivors;', 'int survivors = 0;')
$implementation=$implementation.Replace('delete g_hDeleteTimer[entity];','CloseTimer(entity);').Replace('delete g_hDeleteTimer[i];','CloseTimer(i);')
$implementation=[regex]::Replace($implementation,'(?<![\w.])(\d+\.\d+)(?![\w.])','${1}f')
$code=@"
using System;
using System.Collections.Generic;
public class UpgradePackTests {
    enum Action { Plugin_Continue, Plugin_Handled }
    enum UseType { On }
    enum PropType { Send }
    const PropType Prop_Send=PropType.Send;
    const Action Plugin_Continue=Action.Plugin_Continue, Plugin_Handled=Action.Plugin_Handled;
    const int MaxClients=8,MAXENTITIES=2048,USE_CAPACITY=127,INVALID_ENT_REFERENCE=-1;
    class ArrayList {
        List<int> values=new List<int>();
        public int Length { get { return values.Count; } }
        public int Get(int i) { return values[i]; }
        public int FindValue(int n) { return values.IndexOf(n); }
        public void Push(int n) { values.Add(n); }
        public void Clear() { values.Clear(); }
        public void Erase(int i) { values.RemoveAt(i); }
    }
    class ConVar { public float FloatValue=1; }
    static ConVar g_cvExplosiveMulti=new ConVar(),g_cvIncendiaryMulti=new ConVar();
    static int g_iUseCountOffset=5196;
    static ArrayList[] g_aUsedUpgrades=new ArrayList[MaxClients+1];
    static int[] g_iPackRef=new int[MAXENTITIES+1],g_iPendingUserId=new int[MAXENTITIES+1],g_iInitialCount=new int[MAXENTITIES+1],g_iSuccessfulUses=new int[MAXENTITIES+1];
    static object[] g_hDeleteTimer=new object[MAXENTITIES+1];
    static bool[] g_bExplosive=new bool[MAXENTITIES+1],connected=new bool[MaxClients+1],alive=new bool[MaxClients+1];
    static int[] characters=new int[MaxClients+1],teams=new int[MaxClients+1],primary=new int[MaxClients+1],grants=new int[MaxClients+1];
    static Dictionary<int,int> refs=new Dictionary<int,int>(),counters=new Dictionary<int,int>(),masks=new Dictionary<int,int>(),ammo=new Dictionary<int,int>();
    static Queue<System.Action> frames=new Queue<System.Action>();
    static int checks,denials,removed,serial=1;
    static void Expect(bool ok) { checks++; if(!ok) throw new Exception("Pickup invariant failed #"+checks); }
    static bool IsClientInGame(int n) { return connected[n]; }
    static int GetClientTeam(int n) { return teams[n]; }
    static bool IsPlayerAlive(int n) { return alive[n]; }
    static int GetPlayerWeaponSlot(int n,int slot) { return primary[n]; }
    static int GetClientUserId(int n) { return 1000+n; }
    static int GetClientOfUserId(int uid) { int n=uid-1000; return n>0 && n<=MaxClients && connected[n] ? n : 0; }
    static int EntIndexToEntRef(int entity) { return refs[entity]; }
    static int EntRefToEntIndex(int entRef) { foreach(var pair in refs) if(pair.Value==entRef) return pair.Key; return -1; }
    static int GetEntData(int entity,int offset,int size) { if(offset!=5196 || size!=4) throw new Exception("Wrong counter write"); return counters[entity]; }
    static void SetEntData(int entity,int offset,int value,int size,bool change) { if(offset!=5196 || size!=4) throw new Exception("Wrong counter write"); counters[entity]=value; }
    static int GetEntProp(int entity,PropType prop,string name) {
        if(name=="m_survivorCharacter") return characters[entity];
        if(name=="m_iUsedBySurvivorsMask") return masks[entity];
        if(name=="m_nUpgradedPrimaryAmmoLoaded") return ammo[entity];
        throw new Exception("Unknown property");
    }
    static void SetEntProp(int entity,PropType prop,string name,int n) {
        if(name=="m_iUsedBySurvivorsMask") masks[entity]=n;
        else if(name=="m_nUpgradedPrimaryAmmoLoaded") ammo[entity]=n;
        else throw new Exception("Unknown property write");
    }
    static int RoundToFloor(float n) { return (int)Math.Floor(n); }
    static void PlayDenySound(int n) { denials++; }
    static void AuditPickup(int n,int e) {}
    static void StartPackTimer(int e) {}
    static void RequestFrame(System.Action<int> cb,int data) { frames.Enqueue(()=>cb(data)); }
    static void CloseTimer(int e) { g_hDeleteTimer[e]=null; }
    static void RemoveEntity(int e) { if(e<=MaxClients || !refs.ContainsKey(e)) throw new Exception("Wrong removal target"); OnEntityDestroyed(e); refs.Remove(e); removed++; }
$implementation
    static void Setup(int population=6,int entity=100) {
        refs.Clear(); counters.Clear(); masks.Clear(); ammo.Clear(); frames.Clear(); removed=denials=0;
        for(int i=0;i<=MAXENTITIES;i++) { g_iPackRef[i]=-1; g_iPendingUserId[i]=g_iSuccessfulUses[i]=0; g_hDeleteTimer[i]=null; }
        for(int i=1;i<=MaxClients;i++) { g_aUsedUpgrades[i]=new ArrayList(); connected[i]=alive[i]=i<=population; teams[i]=2; characters[i]=(i-1)%4; primary[i]=500+i; ammo[500+i]=0; grants[i]=0; }
        int entRef=(serial++<<12)|entity; refs[entity]=entRef; g_iPackRef[entity]=entRef; counters[entity]=g_iInitialCount[entity]=4; masks[entity]=0;
        g_cvExplosiveMulti.FloatValue=g_cvIncendiaryMulti.FloatValue=1;
    }
    static bool Pickup(int client,int entity=100,bool nativeSuccess=true) {
        Action result=OnUpgradeUse(entity,client,client,UseType.On,0);
        if(result==Plugin_Continue && nativeSuccess && primary[client]!=-1 && (masks[entity]&(1<<characters[client]))==0) {
            grants[client]++; ammo[primary[client]]=30; masks[entity]|=1<<characters[client]; counters[entity]--;
        }
        OnUpgradeUsePost(entity,client,client,UseType.On,0);
        return result==Plugin_Continue;
    }
    static void Drain() { while(frames.Count>0) frames.Dequeue()(); }
    public static int Run() {
        // Two duplicate survivor models across six players, for each ammo type.
        for(int type=0;type<2;type++) {
            Setup(); g_bExplosive[100]=type==1;
            for(int i=1;i<=6;i++) {
                Expect(Pickup(i)); Expect(grants[i]==1 && ammo[primary[i]]==30); Expect(removed==0);
                Expect(g_iSuccessfulUses[100]==i);
                if(i==4) { Expect(refs.ContainsKey(100)); Expect(!Pickup(1)); Expect(grants[1]==1); }
                Drain(); Expect(refs.ContainsKey(100)==(i<6));
            }
            Expect(removed==1);
        }
        // An unsuccessful native grant must not consume entitlement.
        Setup(2); Expect(Pickup(1,100,false)); Drain(); Expect(g_iSuccessfulUses[100]==0 && g_aUsedUpgrades[1].Length==0 && removed==0);
        Expect(Pickup(1)); Expect(grants[1]==1); Expect(!Pickup(1)); Expect(grants[1]==1);
        primary[2]=-1; Pickup(2,100,false); Drain(); Expect(g_aUsedUpgrades[2].Length==0 && refs.ContainsKey(100));
        primary[2]=502; Pickup(2); Expect(removed==0); Drain(); Expect(removed==1);
        // Dead survivors retain eligibility, and late joiners can claim a surviving pack.
        Setup(3); alive[3]=false; Pickup(1); Pickup(2); Drain(); Expect(removed==0);
        alive[3]=true; connected[4]=alive[4]=true; Pickup(3); Drain(); Expect(removed==0); Pickup(4); Drain(); Expect(removed==1);
        // Takeover merges both histories, then clears the source seat.
        Setup(); int current=refs[100]; g_aUsedUpgrades[1].Push(current); g_aUsedUpgrades[2].Push(current+1);
        MoveUsedUpgrades(1,2); Expect(g_aUsedUpgrades[1].Length==0 && g_aUsedUpgrades[2].Length==2); Expect(!Pickup(2));
        MoveUsedUpgrades(2,1); Expect(g_aUsedUpgrades[2].Length==0 && g_aUsedUpgrades[1].Length==2); Expect(!Pickup(1));
        // A departed survivor no longer blocks cleanup.
        Setup(2); Pickup(1); connected[2]=false; Drain(); Expect(removed==1);
        // Delayed cleanup of a destroyed entity must not remove an index reused by another pack.
        Setup(1); Pickup(1); int oldRef=refs[100]; RemoveEntity(100);
        refs[100]=(serial++<<12)|100; g_iPackRef[100]=refs[100]; counters[100]=4; masks[100]=0; g_iSuccessfulUses[100]=0;
        Drain(); Expect(refs.ContainsKey(100) && refs[100]!=oldRef && removed==1); Expect(g_aUsedUpgrades[1].Length==0);
        // Zero survivors never triggers deletion; explicit ammo multipliers remain bounded.
        Setup(); for(int i=1;i<=MaxClients;i++) connected[i]=false; CheckKillPackage(100); Expect(removed==0);
        Setup(); g_bExplosive[100]=true; g_cvExplosiveMulti.FloatValue=20; Pickup(1); Expect(ammo[primary[1]]==254);
        // Map-end closes owned timers and invalidates references; unload restores a finite stock count.
        Setup(); g_hDeleteTimer[100]=new object(); OnMapEnd(); Expect(g_hDeleteTimer[100]==null && g_iPackRef[100]==-1); CheckPackNextFrame(refs[100]); Expect(removed==0);
        Setup(); Pickup(1); g_hDeleteTimer[100]=new object(); OnPluginEnd(); Expect(counters[100]==3 && g_hDeleteTimer[100]==null);
        return checks;
    }
}
"@
Add-Type -TypeDefinition $code
$checks=[UpgradePackTests]::Run()
"Upgrade packs: $checks pickup, duplicate model, takeover, cleanup and lifecycle checks passed using the real callback bodies and simulated natives."
