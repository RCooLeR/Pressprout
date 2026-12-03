type Words = {
  search: string;
  searchPlaceholder: string;
  searchSubmit: string;
  contentType: string;
  allTypes: string;
  searchEmpty: string;
  clearSearch: string;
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
  backToSearch: string;
  original: string;
  incomplete: string;
  editions: string;
  navigation: string;
};
const messages: Record<string, Words> = {
  en: {
    search: "Search stories",
    searchPlaceholder: "Search by keyword",
    searchSubmit: "Search",
    contentType: "Story type",
    allTypes: "All types",
    searchEmpty: "No stories match your search.",
    clearSearch: "Clear search",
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
    backToSearch: "Back to search results",
    original: "Read on the original site",
    incomplete: "Some parts of this story are available on the original site.",
    editions: "Available languages",
    navigation: "Main navigation",
  },
  uk: {
    search: "Пошук статей",
    searchPlaceholder: "Пошук за ключовим словом",
    searchSubmit: "Шукати",
    contentType: "Тип статті",
    allTypes: "Усі типи",
    searchEmpty: "За вашим запитом статей не знайдено.",
    clearSearch: "Очистити пошук",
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
    backToSearch: "Повернутися до результатів пошуку",
    original: "Читати на оригінальному сайті",
    incomplete: "Деякі частини цієї історії доступні на оригінальному сайті.",
    editions: "Доступні мови",
    navigation: "Головна навігація",
  },
  ar: {
    search: "البحث عن المقالات",
    searchPlaceholder: "ابحث بكلمة مفتاحية",
    searchSubmit: "بحث",
    contentType: "نوع المقالة",
    allTypes: "جميع الأنواع",
    searchEmpty: "لا توجد مقالات تطابق بحثك.",
    clearSearch: "مسح البحث",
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
    backToSearch: "العودة إلى نتائج البحث",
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
