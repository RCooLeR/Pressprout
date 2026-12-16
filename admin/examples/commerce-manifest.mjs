export const aggregate = "commerce.catalog.products";
export const command = "commerce.catalog.save-product";
export const publishCommand = "commerce.catalog.publish-offer";
export const withdrawCommand = "commerce.catalog.withdraw-offer";
export const purgeCommand = "commerce.catalog.purge-product";
export const viewID = "commerce.catalog.product-inspector";
export const widgetID = "commerce.catalog.minor-units";
export const quoteAggregate = "commerce.catalog.quotes";
export const createQuoteCommand = "commerce.catalog.create-quote";
export const quoteViewID = "commerce.catalog.quote-inspector";
export const orderAggregate = "commerce.catalog.orders";
export const createOrderCommand = "commerce.catalog.create-order";
export const orderViewID = "commerce.catalog.order-inspector";

/** @param {import("pressprout-admin/sdk").BackendManifest} backend */
export function commerceManifest(backend) {
  const binding = backend.modules.find((module) => module.package.ID === "commerce.catalog");
  const owner = binding?.package;
  if (!owner) throw new Error("Compile commerce.catalog into the host before building its desk.");
  const translations = {
    "draft-sku": {uk:"SKU чернетки", ar:"رمز SKU للمسودة"},
    "sku-search": {uk:"Пошук за SKU чернетки", ar:"البحث برمز SKU للمسودة"},
    "duplicate-sku": {uk:"Укажіть унікальний SKU для кожного варіанта.", ar:"أدخل رمز SKU مختلفًا لكل خيار."},
    "retry": {uk:"Повторити той самий запит", ar:"إعادة المحاولة بالطلب نفسه"},
    "rejected": {uk:"Запит відхилено. Перевірте чернетку та повторіть спробу.", ar:"رُفض الطلب. راجع المسودة ثم أعد المحاولة."},
    "uncertain": {uk:"Результат не підтверджено. Повторіть той самий запит або завантажте товар.", ar:"النتيجة غير مؤكدة. أعد الطلب نفسه أو حمّل المنتج."},
    "offer-size": {uk:"Пропозиція завелика. Скоротіть SKU або розділіть варіанти між кількома товарами.", ar:"العرض كبير جدًا. اختصر رموز SKU أو وزّع الخيارات على عدة منتجات."},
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
    "remove": { uk: "Видалити варіант", ar: "إزالة المتغير" },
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
      "draft-sku": "Draft SKU",
      "sku-search": "Find by draft SKU",
      "duplicate-sku": "Use a different SKU for each variant.",
      retry: "Retry the same request",
      rejected: "Request rejected. Review the draft and try again.",
      uncertain: "Result unconfirmed. Retry the same request or load the product.",
      "offer-size": "The offer is too large to publish. Shorten SKUs or split the variants across products.",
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
      remove: "Remove variant",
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
  const quoteCopy = {
    "quote-browse-failed": ["Could not browse offers. Try browsing again.", "Не вдалося переглянути пропозиції. Спробуйте ще раз.", "تعذّر استعراض العروض. حاول مجددًا."],
    "quote-load-failed": ["Could not load the saved record. Check its UUID and try loading again.", "Не вдалося завантажити запис. Перевірте UUID та спробуйте ще раз.", "تعذّر تحميل السجل المحفوظ. تحقق من UUID وحاول مجددًا."],
    "quote-receipt": ["Saved. Load the current UUID to see the result.", "Збережено. Завантажте поточний UUID для перегляду результату.", "تم الحفظ. حمّل المعرّف الحالي لرؤية النتيجة."],
    "quote-rejected": ["Request rejected. Review the lines and submit again.", "Запит відхилено. Перевірте позиції та надішліть ще раз.", "رُفض الطلب. راجع البنود وأعد الإرسال."],
    "quote-refresh": ["Refresh line prices", "Оновити ціни позицій", "تحديث أسعار البنود"],
    "quote-unavailable": ["Offer unavailable. Refresh or remove this line.", "Пропозиція недоступна. Оновіть або вилучіть позицію.", "العرض غير متاح. حدّث البند أو أزله."],
    "quote-copy": ["Copy to new quote", "Скопіювати в нову пропозицію", "نسخ إلى عرض سعر جديد"],
    "quote-readable-total": ["Quote total", "Сума пропозиції", "إجمالي عرض السعر"],
    "quote-expired": ["Expired — retained", "Строк дії минув — збережено", "منتهي الصلاحية — محفوظ"],
    "quote-retained": ["Retained price snapshot", "Збережений знімок цін", "لقطة أسعار محفوظة"],
    "quote-expiry-help": [
      "The expiry indicator uses this device’s clock. The original UTC timestamps and immutable prices remain retained.",
      "Індикатор строку дії використовує годинник цього пристрою. Початкові часові позначки UTC та незмінні ціни зберігаються.",
      "يستخدم مؤشر انتهاء الصلاحية ساعة هذا الجهاز. تبقى التوقيتات الأصلية UTC والأسعار الثابتة محفوظة.",
    ],
    "quote-title": ["Price quotes", "Цінові пропозиції", "عروض الأسعار"],
    "quote-scope": [
      "Operator-assisted immutable quotes expire after 15 minutes and remain retained. This view does not create guest checkout, orders, tax, shipping, stock reservations or payments.",
      "Незмінні цінові пропозиції оператора чинні 15 хвилин і залишаються збереженими. Цей інтерфейс не створює гостьове оформлення, замовлення, податки, доставку, резерви чи платежі.",
      "تنتهي صلاحية عروض الأسعار الثابتة التي ينشئها المشغّل بعد 15 دقيقة وتبقى محفوظة. لا تنشئ هذه الواجهة إتمام شراء للزوار أو طلبات أو ضرائب أو شحنًا أو حجوزات مخزون أو مدفوعات.",
    ],
    "quote-quote-i-d": ["Current quote UUID", "UUID поточної пропозиції", "معرّف UUID لعرض السعر الحالي"],
    "quote-saved-i-d": ["Saved quote UUID", "UUID збереженої пропозиції", "معرّف UUID لعرض سعر محفوظ"],
    "quote-new": ["New quote", "Нова пропозиція", "عرض سعر جديد"],
    "quote-load": ["Load quote", "Завантажити пропозицію", "تحميل عرض السعر"],
    "quote-new-confirm": [
      "Start a new quote? The previous request may have completed; its UUID remains the recovery identity.",
      "Почати нову пропозицію? Попередній запит міг завершитися; його UUID залишається ідентифікатором для відновлення.",
      "هل تريد بدء عرض سعر جديد؟ قد يكون الطلب السابق قد اكتمل؛ يبقى معرّف UUID الخاص به هوية الاسترداد.",
    ],
    "quote-load-confirm": [
      "Replace this local quote draft with a retained quote?",
      "Замінити локальну чернетку збереженою пропозицією?",
      "هل تريد استبدال المسودة المحلية بعرض سعر محفوظ؟",
    ],
    "quote-failed": [
      "The quote operation could not be confirmed. Your exact request is retained; load it or explicitly retry the same request.",
      "Не вдалося підтвердити операцію. Точний запит збережено; завантажте його результат або явно повторіть той самий запит.",
      "تعذر تأكيد عملية عرض السعر. تم الاحتفاظ بطلبك كما هو؛ حمّل نتيجته أو أعد الطلب نفسه صراحةً.",
    ],
    "quote-unconfirmed": [
      "Unconfirmed quote request. Its identities and lines are frozen for safe explicit retry.",
      "Непідтверджений запит. Його ідентифікатори й позиції зафіксовано для явного повторення.",
      "طلب عرض سعر غير مؤكد. هوياته وبنوده ثابتة لإعادة المحاولة الصريحة بأمان.",
    ],
    "quote-approved": ["Approved catalog selection", "Вибір зі схваленого каталогу", "اختيار من الكتالوج المعتمد"],
    "quote-browse": ["Browse approved offers", "Переглянути схвалені пропозиції", "تصفح العروض المعتمدة"],
    "quote-empty": [
      "No approved offers on this page.",
      "На цій сторінці немає схвалених пропозицій.",
      "لا توجد عروض معتمدة في هذه الصفحة.",
    ],
    "quote-product": ["Approved product", "Схвалений товар", "المنتج المعتمد"],
    "quote-variant": ["Approved variant", "Схвалений варіант", "الخيار المعتمد"],
    "quote-incompatible": [
      "All lines must use the same currency and minor-unit exponent.",
      "В усіх позиціях мають бути однакові валюта та кількість десяткових знаків.",
      "يجب أن تستخدم جميع البنود العملة نفسها والعدد نفسه من المنازل العشرية.",
    ],
    "quote-add": ["Add quoted line", "Додати позицію", "إضافة بند لعرض السعر"],
    "quote-next": ["Next offer page", "Наступна сторінка пропозицій", "صفحة العروض التالية"],
    "quote-lines": ["Quoted lines", "Позиції пропозиції", "بنود عرض السعر"],
    "quote-quantity": ["Quantity", "Кількість", "الكمية"],
    "quote-remove": ["Remove quoted line", "Видалити позицію", "إزالة بند عرض السعر"],
    "quote-create": ["Create immutable quote", "Створити незмінну пропозицію", "إنشاء عرض سعر ثابت"],
    "quote-retry": ["Retry same quote request", "Повторити той самий запит", "إعادة طلب عرض السعر نفسه"],
    "quote-result": ["Retained server quote", "Збережена серверна пропозиція", "عرض السعر المحفوظ على الخادم"],
    "quote-created": ["Created at UTC", "Створено UTC", "تاريخ الإنشاء UTC"],
    "quote-expires": ["Expires at UTC", "Чинна до UTC", "تاريخ انتهاء الصلاحية UTC"],
    "quote-units": ["Amounts in minor units", "Суми в найменших одиницях валюти", "المبالغ بأصغر وحدات العملة"],
    "quote-exponent": ["Exponent", "Показник", "الأس"],
    "quote-unit": ["Unit amount", "Ціна одиниці", "سعر الوحدة"],
    "quote-line-total": ["Line total", "Сума позиції", "إجمالي البند"],
    "quote-approval": ["Approval / source revision", "Затвердження / версія джерела", "مراجعة الاعتماد / المصدر"],
    "quote-total": [
      "Quote total in minor units",
      "Сума пропозиції в найменших одиницях",
      "إجمالي عرض السعر بأصغر الوحدات",
    ],
  };
  const orderCopy = {
  "order-copy": ["Copy to new order", "Скопіювати в нове замовлення", "نسخ إلى طلب جديد"],
  "order-title": [
    "Prepared orders",
    "Підготовлені замовлення",
    "الطلبات المُحضّرة"
  ],
  "order-readable-total": [
    "Order subtotal",
    "Проміжна сума замовлення",
    "المجموع الفرعي للطلب"
  ],
  "order-expired": [
    "Prepared — pricing review expired",
    "Підготовлено — строк перевірки цін минув",
    "مُحضّر — انتهت مهلة مراجعة الأسعار"
  ],
  "order-retained": [
    "Prepared — review required",
    "Підготовлено — потрібна перевірка",
    "مُحضّر — يتطلب المراجعة"
  ],
  "order-expiry-help": [
    "The review indicator uses this device’s clock. Retained pricing is historical; it does not reserve stock or authorize payment.",
    "Індикатор перевірки використовує годинник цього пристрою. Збережені ціни є історичними даними; вони не резервують товар і не дозволяють оплату.",
    "يستخدم مؤشر المراجعة ساعة هذا الجهاز. الأسعار المحفوظة سجل تاريخي؛ لا تحجز المخزون ولا تسمح بالدفع."
  ],
  "order-scope": [
    "Prepare a new order from current approved offers. Review its fresh subtotal. Customer details, tax, shipping and stock remain unresolved; this action does not accept a quote, confirm a sale or start payment.",
    "Підготуйте нове замовлення за поточними схваленими пропозиціями та перевірте нову проміжну суму. Дані покупця, податки, доставка й залишки ще не визначені; ця дія не приймає цінову пропозицію, не підтверджує продаж і не починає оплату.",
    "حضّر طلبًا جديدًا من العروض المعتمدة الحالية وراجع مجموعه الفرعي الجديد. تبقى بيانات العميل والضرائب والشحن والمخزون دون تسوية؛ لا يقبل هذا الإجراء عرض سعر ولا يؤكد البيع ولا يبدأ الدفع."
  ],
  "order-quote-i-d": [
    "Current order UUID",
    "UUID поточного замовлення",
    "معرّف UUID للطلب الحالي"
  ],
  "order-saved-i-d": [
    "Saved order UUID",
    "UUID збереженого замовлення",
    "معرّف UUID لطلب محفوظ"
  ],
  "order-new": [
    "New prepared order",
    "Нове підготовлене замовлення",
    "طلب مُحضّر جديد"
  ],
  "order-load": [
    "Load prepared order",
    "Завантажити підготовлене замовлення",
    "تحميل الطلب المُحضّر"
  ],
  "order-new-confirm": [
    "Prepare a new order? The previous request may have completed; retain its UUID for recovery.",
    "Підготувати нове замовлення? Попередній запит міг завершитися; збережіть його UUID для відновлення.",
    "هل تريد تحضير طلب جديد؟ قد يكون الطلب السابق قد اكتمل؛ احتفظ بمعرّف UUID لاسترداده."
  ],
  "order-load-confirm": [
    "Replace this local draft with a retained prepared order?",
    "Замінити локальну чернетку збереженим підготовленим замовленням?",
    "هل تريد استبدال المسودة المحلية بطلب مُحضّر محفوظ؟"
  ],
  "order-failed": [
    "Order preparation could not be confirmed. Your exact request is retained; load it or explicitly retry the same request.",
    "Не вдалося підтвердити підготовку замовлення. Точний запит збережено; завантажте його результат або явно повторіть той самий запит.",
    "تعذر تأكيد تحضير الطلب. تم الاحتفاظ بالطلب كما هو؛ حمّل نتيجته أو أعد الطلب نفسه صراحةً."
  ],
  "order-unconfirmed": [
    "Unconfirmed order preparation. Its identities and lines are frozen for explicit retry.",
    "Непідтверджена підготовка замовлення. Ідентифікатори й позиції зафіксовано для явного повторення.",
    "تحضير طلب غير مؤكد. هوياته وبنوده ثابتة لإعادة المحاولة الصريحة."
  ],
  "order-add": [
    "Add order line",
    "Додати позицію замовлення",
    "إضافة بند للطلب"
  ],
  "order-lines": [
    "Prepared order lines",
    "Позиції підготовленого замовлення",
    "بنود الطلب المُحضّر"
  ],
  "order-remove": [
    "Remove order line",
    "Видалити позицію замовлення",
    "إزالة بند الطلب"
  ],
  "order-create": [
    "Prepare order",
    "Підготувати замовлення",
    "تحضير الطلب"
  ],
  "order-retry": [
    "Retry same order request",
    "Повторити той самий запит замовлення",
    "إعادة طلب التحضير نفسه"
  ],
  "order-result": [
    "Retained prepared order",
    "Збережене підготовлене замовлення",
    "الطلب المُحضّر المحفوظ"
  ],
  "order-expires": [
    "Pricing review until UTC",
    "Перевірка цін до UTC",
    "مراجعة الأسعار حتى UTC"
  ],
  "order-total": [
    "Order subtotal in minor units",
    "Проміжна сума в найменших одиницях",
    "المجموع الفرعي بأصغر الوحدات"
  ],
  "order-units": [
    "Exact currency amounts; minor units in parentheses",
    "Точні суми; найменші одиниці в дужках",
    "مبالغ دقيقة؛ أصغر الوحدات بين قوسين"
  ],
  "order-policies": [
    "Unresolved order policies",
    "Невизначені умови замовлення",
    "سياسات الطلب غير المحسومة"
  ],
  "order-prepared": [
    "Prepared only — no sale confirmed",
    "Лише підготовлено — продаж не підтверджено",
    "مُحضّر فقط — لم يُؤكّد البيع"
  ],
  "order-customer": [
    "Customer details",
    "Дані покупця",
    "بيانات العميل"
  ],
  "order-unprovided": [
    "Not provided",
    "Не надано",
    "غير مقدمة"
  ],
  "order-tax": [
    "Tax",
    "Податки",
    "الضرائب"
  ],
  "order-shipping": [
    "Shipping",
    "Доставка",
    "الشحن"
  ],
  "order-unassessed": [
    "Not assessed",
    "Не визначено",
    "غير مُقيّمة"
  ],
  "order-stock": [
    "Stock",
    "Залишки",
    "المخزون"
  ],
  "order-unreserved": [
    "Not reserved",
    "Не зарезервовано",
    "غير محجوز"
  ],
  "order-payment": [
    "Payment",
    "Оплата",
    "الدفع"
  ],
  "order-not-started": [
    "Not started",
    "Не розпочато",
    "لم يبدأ"
  ],
  "order-not-payable": [
    "Subtotal only. Resolve customer details, tax, shipping and stock before confirmation or payment.",
    "Лише проміжна сума. Визначте дані покупця, податки, доставку й наявність перед підтвердженням або оплатою.",
    "هذا مجموع فرعي فقط. سوِّ بيانات العميل والضرائب والشحن والمخزون قبل التأكيد أو الدفع."
  ],
  "order-pricing-revision": [
    "Retained pricing revision",
    "Збережена версія цін",
    "مراجعة الأسعار المحفوظة"
  ]
};
  const orderMessages = Object.fromEntries(Object.entries({
    ...Object.fromEntries(Object.entries(quoteCopy).map(([key, copy]) => [key.replace(/^quote-/, "order-"), copy])),
    ...orderCopy,
  }).map(([key, [en, uk, ar]]) => [key, { en, uk, ar }]));
  const canOrder = (binding.aggregates ?? []).includes(orderAggregate) &&
    (binding.commands ?? []).some((item) => item.id === createOrderCommand && item.aggregate === orderAggregate);
  const quoteMessages = Object.fromEntries(Object.entries(quoteCopy).map(([key, [en, uk, ar]]) => [key, { en, uk, ar }]));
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
      }, ...((binding.aggregates ?? []).includes(quoteAggregate) &&
          (binding.commands ?? []).some((item) => item.id === createQuoteCommand && item.aggregate === quoteAggregate)
        ? [{
          id: quoteViewID, version: 1,
          title: { en: "Price quotes", uk: "Цінові пропозиції", ar: "عروض الأسعار" },
          messages: {
            ...quoteMessages,
            ...(canOrder ? orderMessages : {}),
            "quotes-browse": {en:"Browse retained quotes", uk:"Переглянути збережені пропозиції", ar:"استعراض عروض الأسعار المحفوظة"},
            "quotes-next": {en:"Next quote page", uk:"Наступна сторінка пропозицій", ar:"صفحة العروض التالية"},
            "quotes-empty": {en:"No retained quotes.", uk:"Немає збережених пропозицій.", ar:"لا توجد عروض أسعار محفوظة."},
            "quotes-order": {en:"Copy lines to prepared order", uk:"Скопіювати позиції в підготовлене замовлення", ar:"نسخ البنود إلى طلب مُحضّر"},
            "quotes-source": {en:"Return to original quote", uk:"Повернутися до початкової пропозиції", ar:"العودة إلى عرض السعر الأصلي"},
            "quotes-subtotal": {en:"Quoted subtotal", uk:"Сума пропозиції", ar:"المجموع الفرعي للعرض"},
            "quotes-current": {en:"Current offer subtotal", uk:"Сума за поточними цінами", ar:"المجموع الفرعي الحالي"},
            "quotes-changed": {en:"The subtotal changed. Review before preparing.", uk:"Сума змінилася. Перевірте перед підготовкою.", ar:"تغيّر المجموع. راجعه قبل التحضير."},
            "quotes-incomplete": {en:"Refresh or remove unavailable lines to compare.", uk:"Оновіть або вилучіть недоступні позиції для порівняння.", ar:"حدّث البنود غير المتاحة أو أزلها للمقارنة."},
          },
          aggregates: [aggregate, quoteAggregate, ...(canOrder ? [orderAggregate] : [])],
          commands: [createQuoteCommand, ...(canOrder ? [createOrderCommand] : [])],
        }]
        : []), ...(canOrder
        ? [{
          id: orderViewID, version: 1,
          title: { en: "Prepared orders", uk: "Підготовлені замовлення", ar: "الطلبات المُحضّرة" },
          messages: orderMessages, aggregates: [aggregate, orderAggregate], commands: [createOrderCommand],
        }]
        : [])],
    }],
  };
}
