import {defineMessages} from "./desk-language-packs";
export const mediaPreviewMessages = defineMessages("media-preview-messages", [
  "Approved image preview",
  "Your session ended. Sign in again to preview this image.",
  "Your account can no longer open this preview. The server refused access.",
  "This image version is no longer available.",
  "This image version could not be decoded for preview.",
  "Image preview capacity is busy. Wait a moment, then retry the preview.",
  "Image previews are temporarily unavailable. Try again shortly.",
  "The server returned an unsupported preview image.",
  "The image preview exceeds the 2 MiB display limit.",
  "The preview image could not be read.",
  "The preview request was canceled.",
  "Private image preview",
  "The image preview timed out. Try again.",
  "The image preview could not be loaded. Try again.",
  "The image preview could not be loaded ({status}). Try again.",
  "The preview image could not be displayed. Try again.",
  "Retry image preview",
  "{label} of {name}, version {version}",
  "Loading private image preview…",
  "Loading approved image preview…",
  "Preview of {name}",
]);

export type MediaPreviewLabel = "Private image preview" | "Approved image preview";

export function isMediaPreviewMessage(value: string): value is keyof typeof mediaPreviewMessages {
  return Object.hasOwn(mediaPreviewMessages, value);
}
