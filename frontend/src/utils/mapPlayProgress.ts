const timestampFormat = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  dateStyle: 'short',
  timeStyle: 'short',
  hour12: false,
});

export const formatMapTime = (value?: string | null) =>
  value && !Number.isNaN(Date.parse(value)) ? timestampFormat.format(new Date(value)) : '未知';

export const playStatusLabels: Record<string, string> = {
  playing: '游玩中',
  completed: '已通关',
  interrupted: '游玩中断',
  skipped: '管理员跳过',
};

export const playStatusColors: Record<string, string> = {
  playing: 'green',
  completed: 'blue',
  interrupted: 'orange',
  skipped: 'red',
};

export const playEventLabels: Record<string, string> = {
  ...playStatusLabels,
  entered: '开始游玩',
  chapter: '完成小关',
  wipe: '团灭',
};

export const playReasonLabels: Record<string, string> = {
  empty: '空服',
  map_change: '换图',
  server_restart: '游戏服重启，结果未确认',
};
