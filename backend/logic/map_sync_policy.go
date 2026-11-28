package logic

import (
	"errors"
	"maps"
	"slices"
)

var ErrMapSyncPolicyChanged = errors.New("同步白名单已被修改，请刷新后重试")

type MapSyncPolicy struct {
	Enabled  bool              `json:"enabled"`
	Entries  map[string]string `json:"entries"`
	Revision uint64            `json:"revision"`
}

type MapSyncProtection struct {
	Rules    []string                            `json:"rules"`
	Revision uint64                              `json:"revision"`
	Details  map[string]MapSyncProtectionDetails `json:"details,omitempty"`
}

type MapSyncProtectionDetails struct {
	Title    string `json:"title,omitempty"`
	Filename string `json:"filename,omitempty"`
}

func GetMapSyncProtection() MapSyncProtection {
	managerConfigMutex.RLock()
	defer managerConfigMutex.RUnlock()
	protection := managerConfig.MapSyncProtection
	protection.Rules = append([]string{}, protection.Rules...)
	protection.Details = maps.Clone(protection.Details)
	return protection
}

func SetMapSyncProtection(protection MapSyncProtection) (MapSyncProtection, error) {
	managerConfigMutex.Lock()
	defer managerConfigMutex.Unlock()
	previous := managerConfig.MapSyncProtection
	if protection.Revision != previous.Revision {
		return MapSyncProtection{}, ErrMapSyncPolicyChanged
	}
	protection.Revision++
	protection.Rules = slices.Clone(protection.Rules)
	details := make(map[string]MapSyncProtectionDetails)
	for _, rule := range protection.Rules {
		if detail, ok := protection.Details[rule]; ok {
			details[rule] = detail
		} else if detail, ok := previous.Details[rule]; ok {
			details[rule] = detail
		}
	}
	protection.Details = details
	managerConfig.MapSyncProtection = protection
	if err := saveManagerConfig(); err != nil {
		managerConfig.MapSyncProtection = previous
		return MapSyncProtection{}, err
	}
	return protection, nil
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
