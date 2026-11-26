export const mediaPreviewMessages = {
  "Approved image preview": "Попередній перегляд схваленого зображення",
  "Your session ended. Sign in again to preview this image.": "Сеанс завершився. Увійдіть знову, щоб переглянути зображення.",
  "Your account can no longer open this preview. The server refused access.": "Ваш обліковий запис більше не має доступу до цього попереднього перегляду.",
  "This image version is no longer available.": "Ця версія зображення більше недоступна.",
  "This image version could not be decoded for preview.": "Не вдалося декодувати цю версію зображення для попереднього перегляду.",
  "Image preview capacity is busy. Wait a moment, then retry the preview.": "Сервіс попереднього перегляду завантажений. Зачекайте й повторіть спробу.",
  "Image previews are temporarily unavailable. Try again shortly.": "Попередній перегляд зображень тимчасово недоступний. Спробуйте трохи згодом.",
  "The server returned an unsupported preview image.": "Сервер повернув зображення в непідтримуваному форматі.",
  "The image preview exceeds the 2 MiB display limit.": "Розмір зображення для попереднього перегляду перевищує 2 МіБ.",
  "The preview image could not be read.": "Не вдалося прочитати зображення для попереднього перегляду.",
  "The preview request was canceled.": "Запит на попередній перегляд скасовано.",
  "Private image preview": "Попередній перегляд приватного зображення",
  "The image preview timed out. Try again.": "Час очікування попереднього перегляду вичерпано. Спробуйте ще раз.",
  "The image preview could not be loaded. Try again.": "Не вдалося завантажити зображення для попереднього перегляду. Спробуйте ще раз.",
  "The image preview could not be loaded ({status}). Try again.": "Не вдалося завантажити зображення для попереднього перегляду (код {status}). Спробуйте ще раз.",
  "The preview image could not be displayed. Try again.": "Не вдалося показати зображення. Спробуйте ще раз.",
  "Retry image preview": "Повторити попередній перегляд",
  "{label} of {name}, version {version}": "{label} «{name}», версія {version}",
  "Loading private image preview…": "Завантажуємо попередній перегляд приватного зображення…",
  "Loading approved image preview…": "Завантажуємо попередній перегляд схваленого зображення…",
  "Preview of {name}": "Попередній перегляд «{name}»"
};

export type MediaPreviewLabel = "Private image preview" | "Approved image preview";

export function isMediaPreviewMessage(value: string): value is keyof typeof mediaPreviewMessages {
  return Object.hasOwn(mediaPreviewMessages, value);
}
