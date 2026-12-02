type Words = {
  home: string;
  latest: string;
  intro: string;
  language: string;
  loading: string;
  empty: string;
  error: string;
  retry: string;
  more: string;
  back: string;
  original: string;
  incomplete: string;
  editions: string;
  navigation: string;
};
const messages: Record<string, Words> = {
  en: {
    home: "Reading Room",
    latest: "Latest stories",
    intro: "Ideas, stories and perspectives worth your time.",
    language: "Language",
    loading: "Loading stories…",
    empty: "No stories here yet.",
    error: "We couldn’t load this page.",
    retry: "Try again",
    more: "More stories",
    back: "All stories",
    original: "Read on the original site",
    incomplete: "Some parts of this story are available on the original site.",
    editions: "Available languages",
    navigation: "Main navigation",
  },
  uk: {
    home: "Читальня",
    latest: "Нові історії",
    intro: "Ідеї, історії та погляди, варті вашого часу.",
    language: "Мова",
    loading: "Завантаження історій…",
    empty: "Тут поки немає історій.",
    error: "Не вдалося завантажити сторінку.",
    retry: "Спробувати знову",
    more: "Більше історій",
    back: "Усі історії",
    original: "Читати на оригінальному сайті",
    incomplete: "Деякі частини цієї історії доступні на оригінальному сайті.",
    editions: "Доступні мови",
    navigation: "Головна навігація",
  },
  ar: {
    home: "غرفة القراءة",
    latest: "أحدث القصص",
    intro: "أفكار وقصص ووجهات نظر تستحق وقتك.",
    language: "اللغة",
    loading: "جارٍ تحميل القصص…",
    empty: "لا توجد قصص هنا بعد.",
    error: "تعذر تحميل هذه الصفحة.",
    retry: "حاول مجددًا",
    more: "المزيد من القصص",
    back: "كل القصص",
    original: "اقرأ على الموقع الأصلي",
    incomplete: "تتوفر بعض أجزاء هذه القصة على الموقع الأصلي.",
    editions: "اللغات المتاحة",
    navigation: "التنقل الرئيسي",
  },
};
export function words(locale: string): Words {
  return messages[locale.split("-")[0]?.toLowerCase() || ""] || messages.en!;
}

// Explicit script subtags take precedence over language defaults. Kurdish defaults to Latin.
export function isRightToLeft(locale: string): boolean {
  const parts = locale.split("-");
  const script = parts.slice(1).find((part) => /^[A-Za-z]{4}$/.test(part))
    ?.toLowerCase();
  if (script) {
    return new Set(["arab", "hebr", "syrc", "thaa", "nkoo", "adlm", "rohg"])
      .has(script);
  }
  return new Set(["ar", "fa", "he", "ur", "ps", "dv"]).has(
    parts[0]?.toLowerCase() || "",
  );
}
