package logic

import (
	"errors"
	"maps"
)

var ErrMapSyncPolicyChanged = errors.New("同步白名单已被修改，请刷新后重试")

type MapSyncPolicy struct {
	Enabled  bool              `json:"enabled"`
	Entries  map[string]string `json:"entries"`
	Revision uint64            `json:"revision"`
}

func GetMapSyncPolicy() MapSyncPolicy {
	managerConfigMutex.RLock()
	defer managerConfigMutex.RUnlock()
	policy := managerConfig.MapSyncPolicy
	policy.Entries = maps.Clone(policy.Entries)
	if policy.Entries == nil {
		policy.Entries = map[string]string{}
	}
	return policy
}

func SetMapSyncPolicy(policy MapSyncPolicy) (MapSyncPolicy, error) {
	managerConfigMutex.Lock()
	defer managerConfigMutex.Unlock()
	previous := managerConfig.MapSyncPolicy
	if policy.Revision != previous.Revision {
		return MapSyncPolicy{}, ErrMapSyncPolicyChanged
	}
	policy.Revision++
	policy.Entries = maps.Clone(policy.Entries)
	managerConfig.MapSyncPolicy = policy
	if err := saveManagerConfig(); err != nil {
		managerConfig.MapSyncPolicy = previous
		return MapSyncPolicy{}, err
	}
	return policy, nil
}
