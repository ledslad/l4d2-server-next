const names = new Intl.Collator('zh-CN', { numeric: true });

export function comparePackageNames(left: string, right: string): number {
  return names.compare(left, right) || (left < right ? -1 : Number(left > right));
}

export function groupMapPackages<T extends { name: string }>(
  files: T[],
  dependencies: (file: T) => readonly string[],
  compare: (left: T, right: T) => number,
  mainPriority: (file: T) => number,
): [T, ...T[]][] {
  const entries = new Map(files.map((file) => [file.name, { file, links: new Set<string>() }]));
  for (const [name, entry] of entries) {
    for (const dependency of dependencies(entry.file)) {
      const related = entries.get(dependency);
      if (!related || dependency === name) continue;
      entry.links.add(dependency);
      related.links.add(name);
    }
  }

  const groups: [T, ...T[]][] = [];
  const remaining = new Set(entries.keys());
  for (const [name, first] of entries) {
    if (!remaining.delete(name)) continue;
    const group: [T, ...T[]] = [first.file];
    const pending = [first];
    for (const entry of pending) {
      for (const linked of entry.links) {
        if (!remaining.delete(linked)) continue;
        const related = entries.get(linked)!;
        group.push(related.file);
        pending.push(related);
      }
    }
    group.sort(compare);
    let lead = 0;
    let priority = mainPriority(group[0]);
    for (const [index, file] of group.entries()) {
      const candidate = mainPriority(file);
      if (candidate > priority) {
        lead = index;
        priority = candidate;
      }
    }
    if (lead > 0) group.unshift(...group.splice(lead, 1));
    groups.push(group);
  }
  return groups;
}

export function packageGroupRowClasses<T extends { name: string }>(groups: T[][]): Map<string, string> {
  const classes = new Map<string, string>();
  for (const group of groups) {
    if (group.length < 2) continue;
    for (const [index, file] of group.entries()) {
      const edge = index === 0 ? ' package-group-start' : index === group.length - 1 ? ' package-group-end' : '';
      classes.set(file.name, `package-group${edge}`);
    }
  }
  return classes;
}
