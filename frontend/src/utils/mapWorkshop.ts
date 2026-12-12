import type { MapWorkshopMeta } from '../services/api';

// Keep ordinary accents while removing stacked decorations that escape the line box.
export function displayAuthor(value?: string) {
  return (value || '').normalize('NFC').replace(/[\u0300-\u036f]{3,}/gu, '').trim();
}

export function getWorkshopPreviewURL(workshop?: MapWorkshopMeta | null): string {
  try {
    const url = new URL(workshop?.preview_url || '');
    return ['https:', 'http:'].includes(url.protocol) ? url.href : '';
  } catch {
    return '';
  }
}

export function getWorkshopSteamURL(workshop?: MapWorkshopMeta | null): string {
  return /^\d+$/.test(workshop?.workshop_id || '')
    ? `https://steamcommunity.com/sharedfiles/filedetails/?id=${workshop!.workshop_id}`
    : '';
}
