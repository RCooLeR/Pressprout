export const aggregate = "commerce.catalog.products";
export const command = "commerce.catalog.save-product";
export const publishCommand = "commerce.catalog.publish-offer";
export const withdrawCommand = "commerce.catalog.withdraw-offer";
export const purgeCommand = "commerce.catalog.purge-product";
export const viewID = "commerce.catalog.product-inspector";
export const widgetID = "commerce.catalog.minor-units";

/** @param {import("pressprout-admin/sdk").BackendManifest} backend */
export function commerceManifest(backend) {
  const owner = backend.modules.find((module) => module.package.ID === "commerce.catalog")?.package;
  if (!owner) throw new Error("Compile commerce.catalog into the host before building its desk.");
  const translations = {
    "catalog": { uk: "Каталог товарів", ar: "كتالوج المنتجات" },
    "scope": { uk: "Один товар за раз. Пропозиція публікується окремою командою. Статті визначають, де вона з’явиться. Цей інтерфейс не забезпечує глобальну унікальність SKU, облік залишків чи платежі.", ar: "منتج واحد في كل مرة. يتطلب نشر العرض إجراءً صريحًا، وتحدد المقالات مواضع ظهوره. لا توفر هذه الواجهة تفرد رموز SKU على مستوى الكتالوج أو إدارة المخزون أو المدفوعات." },
    "browse": { uk: "Переглянути товари", ar: "استعراض المنتجات" },
    "next": { uk: "Наступна сторінка", ar: "الصفحة التالية" },
    "empty": { uk: "На цій сторінці немає товарів.", ar: "لا توجد منتجات في هذه الصفحة." },
    "more-variants": { uk: "інших варіантів", ar: "متغيرات إضافية" },
    "record": { uk: "UUID товару", ar: "معرّف UUID للمنتج" },
    "load": { uk: "Завантажити товар", ar: "تحميل المنتج" },
    "new": { uk: "Новий товар", ar: "منتج جديد" },
    "replace": { uk: "Замінити цю незбережену чернетку товару?", ar: "هل تريد استبدال مسودة المنتج غير المحفوظة؟" },
    "version": { uk: "Версія", ar: "الإصدار" },
    "unsaved": { uk: "Незбережена чернетка", ar: "مسودة غير محفوظة" },
    "saved": { uk: "Чернетку збережено", ar: "حُفظت المسودة" },
    "currency": { uk: "Код валюти", ar: "رمز العملة" },
    "exponent": { uk: "Кількість десяткових знаків", ar: "عدد المنازل العشرية" },
    "variant": { uk: "Варіант", ar: "متغير" },
    "sku": { uk: "SKU", ar: "SKU" },
    "sale": { uk: "Ціна в найменших одиницях валюти", ar: "السعر بأصغر وحدات العملة" },
    "cost": { uk: "Приватна собівартість у найменших одиницях валюти", ar: "تكلفة المورد الخاصة بأصغر وحدات العملة" },
    "add": { uk: "Додати варіант", ar: "إضافة متغير" },
    "save": { uk: "Зберегти чернетку товару", ar: "حفظ مسودة المنتج" },
    "loaded-product": { uk: "Завантажений товар", ar: "المنتج المحمّل" },
    "kind": { uk: "Вид товару", ar: "نوع المنتج" },
    "unclassified": { uk: "Не визначено", ar: "غير مصنف" },
    "digital": { uk: "Цифровий", ar: "رقمي" },
    "physical": { uk: "Фізичний", ar: "مادي" },
    "publish": { uk: "Опублікувати пропозицію", ar: "نشر العرض" },
    "withdraw": { uk: "Відкликати пропозицію", ar: "سحب العرض" },
    "purge": { uk: "Остаточно видалити товар", ar: "حذف المنتج نهائيًا" },
    "offer-unpublished": { uk: "Опублікованої пропозиції немає", ar: "لا يوجد عرض منشور" },
    "offer-published": { uk: "Опублікована пропозиція", ar: "عرض منشور" },
    "offer-withdrawn": { uk: "Відкликана пропозиція", ar: "عرض مسحوب" },
    "offer-revision": { uk: "Редакція пропозиції", ar: "مراجعة العرض" },
    "offer-source": { uk: "Версія затвердженого джерела", ar: "إصدار المصدر المعتمد" },
    "draft-boundary": { uk: "Збереження чернетки не змінює опубліковану пропозицію. Щоб оновити публічні ціни й варіанти, окремо опублікуйте збережену чернетку.", ar: "لا يغيّر حفظ المسودة العرض المنشور. انشر المسودة المحفوظة صراحةً لتحديث الأسعار والمتغيرات العامة." },
    "legacy": { uk: "Товар старого формату: виберіть його вид, збережіть чернетку, а потім окремо опублікуйте пропозицію.", ar: "منتج بالتنسيق القديم: اختر نوعه، واحفظ المسودة، ثم انشر العرض صراحةً." },
    "reload-required": { uk: "Перед наступною командою завантажте товар повторно. Локальні зміни чернетки збережено.", ar: "أعد تحميل المنتج قبل تنفيذ أمر آخر. احتُفظ بتغييرات المسودة المحلية." },
    "withdraw-confirm": { uk: "Відкликати пропозицію з усіх статей, що посилаються на цей товар?", ar: "هل تريد سحب العرض من جميع المقالات التي تشير إلى هذا المنتج؟" },
    "purge-confirm": { uk: "Остаточно видалити чернетку товару та збережене затвердження? Його UUID не можна буде використати повторно.", ar: "هل تريد حذف مسودة المنتج واعتماده المحفوظ نهائيًا؟ لن يمكن إعادة استخدام معرّف UUID الخاص به." },
    "failed": { uk: "Не вдалося підтвердити результат операції. Перед повторною спробою завантажте товар повторно; локальну чернетку збережено.", ar: "تعذر تأكيد نتيجة العملية. أعد تحميل المنتج قبل المحاولة مجددًا؛ احتُفظ بالمسودة المحلية." },
  };
  const messages = Object.fromEntries(
    Object.entries({
      catalog: "Commerce catalog",
      scope:
        "One product aggregate at a time. Offer publication is explicit. Native articles control where an offer appears. Global SKU uniqueness, stock and payments are not provided by this view.",
      browse: "Browse products",
      next: "Next page",
      empty: "No products on this page.",
      "more-variants": "more variants",
      record: "Product UUID",
      load: "Load product",
      new: "New product",
      replace: "Replace this unsaved product draft?",
      version: "Version",
      unsaved: "Unsaved draft",
      saved: "Saved draft",
      currency: "Currency code",
      exponent: "Minor-unit exponent",
      variant: "Variant",
      sku: "SKU",
      sale: "Sale amount in minor units",
      cost: "Private supplier cost in minor units",
      add: "Add variant",
      save: "Save product draft",
      "loaded-product": "Loaded product",
      kind: "Product kind",
      unclassified: "Unclassified",
      digital: "Digital",
      physical: "Physical",
      publish: "Publish offer",
      withdraw: "Withdraw offer",
      purge: "Purge product",
      "offer-unpublished": "No published offer",
      "offer-published": "Published offer",
      "offer-withdrawn": "Withdrawn offer",
      "offer-revision": "Offer revision",
      "offer-source": "Approved source version",
      "draft-boundary": "Saving a draft leaves the published offer unchanged. Publish the saved draft explicitly to update public prices and variants.",
      legacy: "Legacy product: choose its kind, save the draft, then publish an offer explicitly.",
      "reload-required": "Reload this product before another command. Local draft changes have been kept.",
      "withdraw-confirm": "Withdraw this offer from every native article that references this product?",
      "purge-confirm": "Permanently clear this product draft and retained approval? Its UUID cannot be reused.",
      failed: "The operation could not be confirmed. Reload the product before retrying; your local draft has been kept.",
    }).map(([key, en]) => [key, { en, ...translations[key] }]),
  );
  return {
    api: "pressprout.admin",
    version: 1,
    extensions: [{
      owner,
      widgets: [{ id: widgetID, version: 1, kind: "text" }],
      views: [{
        id: viewID,
        version: 1,
        title: { en: "Product inspector", uk: "Інспектор товарів", ar: "فاحص المنتجات" },
        messages,
        aggregates: [aggregate],
        commands: [command, publishCommand, withdrawCommand, purgeCommand],
      }],
    }],
  };
}
