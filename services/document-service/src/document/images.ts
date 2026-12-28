/**
 * Embedded images: the only kind of picture this service ever places on a page.
 */

/** Raster image carried entirely in the markup. Anything else (http, file, svg, blob …) is refused. */
export const DATA_IMAGE_PATTERN = /^data:image\/(png|jpeg|jpg|gif|webp|bmp);base64,([A-Za-z0-9+/=]+)$/i;

export interface DataImage {
  mime: 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp' | 'image/bmp';
  /** File extension used inside PPTX/DOCX packages. */
  extension: 'png' | 'jpg' | 'gif' | 'webp' | 'bmp';
  base64: string;
}

/** Parses a data: image URL, or returns null when it is not one. */
export function parseDataImage(value: string): DataImage | null {
  const match = DATA_IMAGE_PATTERN.exec(value.replace(/\s+/g, ''));
  if (!match) return null;
  const type = (match[1] ?? 'png').toLowerCase();
  const normalized = type === 'jpg' ? 'jpeg' : type;
  return {
    mime: `image/${normalized}` as DataImage['mime'],
    extension: normalized === 'jpeg' ? 'jpg' : (normalized as DataImage['extension']),
    base64: match[2] ?? '',
  };
}
