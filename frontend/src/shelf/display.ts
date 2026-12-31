import { batchTagHeadings } from '../editor'
import type { Member, Tag } from './api'

export const tagKey = (tag: Tag) => JSON.stringify([tag.namespace, tag.name, tag.nameHash || ''])

export { batchTagHeading as tagType } from '../editor'

export function tagLabel(tag: Tag, includeName = false) {
  const name = tag.displayName || tag.name
  const original = includeName && tag.name && name !== tag.name ? `（${tag.name}）` : ''
  return name + original + (tag.nameHash ? '（原名带图）' : '')
}

export function tagMatches(tag: Tag, text: string) {
  return [tag.name, tag.displayName].some(value => value.toLowerCase().includes(text))
}

export function labeledTags(tags: Tag[]) {
  const key = (tag: Tag) => JSON.stringify([tag.namespace, tag.displayName || tag.name])
  const seen = new Set<string>()
  const shared = new Set<string>()
  for (const tag of tags) {
    const name = key(tag)
    if (seen.has(name)) shared.add(name)
    seen.add(name)
  }
  return tags.map(tag => ({ tag, label: tagLabel(tag, shared.has(key(tag))) }))
}

export { chapterNumber } from './history'

export function pageCounts(members: Member[]) {
  let known = 0
  let pages = 0
  for (const m of members) {
    if (m.pageCount) {
      pages += m.pageCount
      known++
    }
  }
  return !known ? '— 页' : (known < members.length ? '≥ ' : '') + pages + ' 页'
}

function distinct(values: (string | undefined)[]) {
  return [...new Set(values.map(item => item?.trim() || '').filter(Boolean))]
}

export function metadata(members: Member[]) {
  // A series keeps the first appearance of each tag in chapter order.
  const groups = new Map(Object.keys(batchTagHeadings).map(ns => [ns, new Map<string, Tag>()]))
  for (const m of members) {
    for (const tag of m.tagDetails ?? []) {
      if (!groups.has(tag.namespace)) groups.set(tag.namespace, new Map())
      const tags = groups.get(tag.namespace)!
      if (!tags.has(tagKey(tag))) tags.set(tagKey(tag), tag)
    }
  }
  const rows = Array.from(groups, ([namespace, group]) => ({
    namespace, items: labeledTags([...group.values()]),
  })).filter(row => row.items.length)
  const languageTags = [...groups.get('language')!.values()]
  const languages = distinct(members.map(m => m.language))
    .filter(value => !languageTags.some(t => t.name === value || t.displayName === value))
  return {
    authors: rows.filter(row => ['artist', 'group', 'cosplayer'].includes(row.namespace)),
    tags: rows.filter(row => !['artist', 'group', 'cosplayer'].includes(row.namespace)),
    languages: languages.join('、'),
    categories: distinct(members.map(m => m.category)).join('、'),
    groups: distinct(members.map(m => m.group)).join('、'),
    notes: distinct(members.map(m => m.notes)).join('\n\n'),
  }
}
