module.exports = async function verify(page) {
  const api = "http://127.0.0.1:38090";
  const url = "http://127.0.0.1:35173/configurator";
  const context = await page.context().browser().newContext();
  const tab = await context.newPage();
  tab.setDefaultTimeout(5000);
  const button = (name) => tab.getByRole("button", { name, exact: true });
  const dialog = tab.getByRole("dialog");
  const items = dialog.locator(".catalog-products > li");
  const summary = tab.locator(".config-summary");
  const normalized = (text) => text.replace(/\s+/g, " ");
  const check = (condition, name) => {
    if (!condition) throw new Error(name);
  };
  const publish = async (version) => {
    const response = await tab.request.post(api + "/fixture/" + version);
    check(response.status() === 204, "publish " + version);
  };
  const responseFrom = (path) => tab.waitForResponse((response) =>
    new URL(response.url()).pathname === "/api/pilot/" + path);
  const submit = async (trigger, path, status = 200) => {
    const pending = responseFrom(path);
    await trigger();
    const response = await pending;
    const body = await response.json();
    check(response.status() === status, path + " " + response.status() + " " + JSON.stringify(body));
    return body;
  };
  const edit = (name, status = 200) => submit(() => button(name).click(), "configurator", status);
  const open = async (name) => {
    await button(name).click();
    await items.first().waitFor();
  };
  const add = async (category, sku, label = "Добавить", verb = "Выбрать") => {
    await open(verb + ": " + category);
    return edit(label + ": " + sku + ", " + sku);
  };
  const total = async (amount) =>
    check(normalized(await summary.locator(".config-total").innerText()) === amount + " ₸", "total " + amount);
  const direct = async (build, action, code) => {
    const request = await tab.request.post(api + "/api/pilot/configurator", { data: {
      context: {
        requestId: "issue37-direct-" + code, sessionId: "issue37-direct", revision: build.revision,
        catalogVersion: build.catalogVersion, cityId: build.cityId, needs: build.needs,
        lines: build.lines.map(({ lineId, sku, quantity, owned }) => ({ lineId, sku, quantity, owned })),
      },
      action,
    } });
    const body = await request.json();
    check(code ? request.status() === 422 && body.code === code : request.ok(), "direct " + (code ?? action.type));
    return body;
  };
  const outcomes = [];
  try {
    await publish("none");
    const missing = await submit(() => tab.goto(url), "preview", 503);
    check(missing.code === "catalog_unavailable", "GSC-07 missing slice");
    await button("Повторить проверку").waitFor();
    await publish("issue37-a");
    await submit(() => button("Повторить проверку").click(), "preview");
    check(await button("Выбрать: Корпус").count() === 0, "GSC-02 starter gate");
    for (const cityId of ["ala", "ast"]) {
      const request = await tab.request.get(api + "/api/pilot/catalog", {
        params: { category: "gpu", cityId, limit: 15, purchasableOnly: true },
      });
      const result = await request.json();
      check(request.ok() && result.catalogVersion === "issue37-a" && result.items.length === 15 &&
        result.items.every((item) => item.availability === "local") && result.nextCursor, "GSC-03 city " + cityId);
    }
    await open("Выбрать: Видеокарта");
    check(await items.count() === 15, "GSC-03 first page size");
    await dialog.getByRole("combobox").selectOption("priceDesc");
    await submit(() => button("Найти").click(), "catalog");
    check((await items.first().innerText()).includes("GPU-17"), "GSC-03 price sort");
    await button("Фильтры").click();
    await dialog.getByRole("checkbox", { name: "Beta", exact: true }).check();
    await submit(() => button("Найти").click(), "catalog");
    check(await items.count() === 8 && (await items.first().innerText()).includes("GPU-16"), "GSC-03 brand filter");
    const search = dialog.getByRole("searchbox");
    await search.fill("GPU-02");
    await submit(() => button("Найти").click(), "catalog");
    check(await items.count() === 1 && (await items.first().innerText()).includes("GPU-02"), "GSC-03 search");
    await search.fill("no-such-product");
    await submit(() => button("Найти").click(), "catalog");
    await dialog.getByText("Товары не найдены").waitFor();
    await submit(() => button("Сбросить").click(), "catalog");
    await publish("issue37-b");
    const stalePage = await submit(() => button("Дальше").click(), "catalog", 409);
    check(stalePage.code === "catalog_changed", "GSC-03 stale cursor");
    await submit(() => button("Обновить каталог").click(), "catalog");
    check(await items.count() === 15, "GSC-03 reset after stale cursor");
    await tab.route("**/api/pilot/catalog?*", (route) =>
      route.fulfill({ status: 500, contentType: "application/json", body: "{}" }), { times: 1 });
    await submit(() => button("Дальше").click(), "catalog", 500);
    await submit(() => dialog.getByRole("button", { name: "Повторить", exact: true }).click(), "catalog");
    check(await items.count() === 2, "GSC-03 page 2 after retry");
    outcomes.push("GSC-03: 15/2, sort, filter, search, empty, 409 and retry after 500");

    await button("Закрыть поиск").click();
    await publish("issue37-a");
    await submit(() => tab.reload(), "preview");
    await open("Выбрать: Видеокарта");
    await dialog.getByRole("checkbox", { name: "Показывать отсутствующие" }).check();
    await search.fill("GPU-Sold");
    await button("Найти").click();
    check(await button("Добавить: GPU-Sold, GPU-Sold").isDisabled(), "GSC-04 unavailable purchase");
    await button("Закрыть поиск").click();
    await add("Видеокарта", "GPU-01");
    await add("Оперативная память", "RAM-01");
    await add("Процессор", "CPU-01", "Уже есть");
    await total("30 000");

    const budget = tab.getByRole("textbox", { name: "Бюджет, ₸" });
    await budget.fill("25000");
    await edit("Применить бюджет");
    check(normalized(await summary.innerText()).includes("Превышение бюджета на 5 000 ₸"), "GSC-05 excess");
    for (const invalid of ["2.5", "-1"]) {
      await budget.fill(invalid);
      await button("Применить бюджет").click();
      await tab.getByText("Укажите бюджет целым числом в тенге.").waitFor();
      check(normalized(await summary.innerText()).includes("Бюджет 25 000 ₸"), "GSC-05 keep budget");
    }
    await budget.fill("");
    await edit("Применить бюджет");
    check(!(await summary.innerText()).includes("Превышение бюджета"), "GSC-05 clear budget");
    await total("30 000");
    await budget.fill("25000");
    await edit("Применить бюджет");
    await add("Накопители", "SSD-01");
    await publish("issue37-b");
    const partial = await submit(() => tab.reload(), "preview");
    check(partial.build.incompletePrice && partial.build.overBudgetKzt === null, "GSC-05 API partial");
    await summary.getByText("Сумма неполная.", { exact: false }).waitFor();
    await total("30 000");
    check(!(await tab.locator("main").innerText()).includes("Превышение бюджета"), "GSC-05 hide excess");
    const withoutSSD = await edit("Удалить: SSD-01");
    const action = { type: "add", sku: "SSD-01", quantity: 1, owned: false };
    const added = await direct(withoutSSD.build, action);
    check(added.build.knownTotalKzt === 30000 && added.build.incompletePrice &&
      added.build.overBudgetKzt === null && added.build.lines.find((line) => line.sku === "SSD-01")?.product.priceKzt === null,
    "GSC-05 direct add without price");
    for (const sku of ["SSD-Unknown", "SSD-Zero"]) {
      await direct(withoutSSD.build, { ...action, sku }, "not_available");
    }
    await open("Выбрать: Накопители");
    await dialog.getByRole("checkbox", { name: "Показывать отсутствующие" }).check();
    for (const [label, sku] of [["Добавить в смету", "SSD-Unknown"], ["Добавить", "SSD-Zero"]]) {
      check(await button(label + ": " + sku + ", " + sku).isDisabled(), "GSC-05 blocked " + sku);
      check(await button("Уже есть: " + sku + ", " + sku).isEnabled(), "GSC-05 owned " + sku);
    }
    await edit("Добавить в смету: SSD-01, SSD-01");
    await tab.locator(".selected-part").getByText("Цена уточняется").waitFor();
    await total("30 000");
    check(!(await tab.locator("main").innerText()).includes("Превышение бюджета"), "GSC-05 no excess after add");
    outcomes.push("GSC-05: add confirmed stock without price, reject unknown stock and zero price, refresh partial sum");
    outcomes.push("GSC-07: 503/retry and IndexedDB restore");

    await open("Заменить: GPU-01");
    await button("Закрыть поиск").click();
    check(await button("Удалить: GPU-01").count() === 1, "GSC-04 cancel replace");
    await open("Заменить: GPU-01");
    await publish("issue37-a");
    const staleEdit = await edit("Заменить: GPU-02, GPU-02", 409);
    check(staleEdit.code === "catalog_changed", "GSC-04 stale replace");
    await tab.getByText("Проверьте обновлённую цену", { exact: false }).waitFor();
    await open("Заменить: GPU-01");
    const replaced = await edit("Заменить: GPU-02, GPU-02");
    check(replaced.build.lines.some((line) => line.sku === "GPU-02" &&
      partial.build.lines.some((old) => old.sku === "GPU-01" && old.lineId === line.lineId)),
    "GSC-04 stable line ID");
    check(replaced.build.knownTotalKzt === 37000 && replaced.build.lines.length === 4, "GSC-04 recompute");

    const lateAction = await add("Материнская плата", "Board-ATX", "Добавить в смету");
    const withExtraMemory = await add("Оперативная память", "RAM-02", "Добавить", "Добавить ещё");
    check(withExtraMemory.build.lines.filter((line) => line.product.category === "memory").length === 2, "GSC-02 second memory line");
    const withoutCPU = await edit("Удалить: CPU-01");
    check(withoutCPU.build.lines.some((line) => line.sku === "Board-ATX"), "GSC-02 keep late part");
    await direct(withoutCPU.build, { type: "add", sku: "Case-Small", quantity: 1, owned: false }, "starter_incomplete");
    await direct(lateAction.build, {
      type: "replace", lineId: lateAction.build.lines.find((line) => line.sku === "GPU-02").lineId, sku: "GPU-Sold",
    }, "not_available");
    outcomes.push("GSC-02: gate, repeat memory, preserve board, 422 starter_incomplete");

    await add("Процессор", "CPU-01", "Уже есть");
    await add("Корпус", "Case-Small", "Добавить в смету");
    const compatible = await add("Охлаждение процессора", "Cooler-160", "Добавить в смету");
    for (const [rule, part, reason] of [["03.1", "Board-ATX", "формат платы ATX"], ["07.1", "Cooler-160", "Высота кулера 160"]]) {
      check(compatible.build.checks.some((item) => item.ruleId === rule && item.state === false), "API conflict " + rule);
      const card = tab.locator(".compatibility-check").filter({ hasText: reason });
      await card.getByRole("link", { name: new RegExp(part) }).waitFor();
      await card.getByRole("link", { name: /Case-Small/ }).waitFor();
      await card.getByRole("button", { name: "Как исправить" }).click();
      await card.locator(".compatibility-panel__details p").first().waitFor();
    }
    await add("Блок питания", "PSU-01");
    await summary.getByText("Состав заполнен").waitFor();
    await edit("Удалить: Case-Small");
    check(await tab.locator(".compatibility-check").filter({ hasText: /формат платы ATX|Высота кулера 160/ }).count() === 0, "GSC-06 clear conflicts");
    const unknown = await add("Корпус", "Case-Unknown", "Добавить в смету");
    check(!unknown.build.checks.some((item) => ["03.1", "07.1"].includes(item.ruleId)), "GSC-06 missing specs");
    const deleted = await edit("Удалить: GPU-02");
    check(deleted.build.lines.length === unknown.build.lines.length - 1 &&
      deleted.build.lines.every((line) => unknown.build.lines.some((old) => old.lineId === line.lineId)),
    "GSC-04 remove target only");
    outcomes.push("GSC-04: disabled, cancel, replace, stable line ID, 422, 409, remove");
    outcomes.push("GSC-06: diagnostics, details, completion with conflicts, removal, missing specs");

    const temporary = await context.newPage();
    await temporary.addInitScript(() => Object.defineProperty(window, "indexedDB", { value: undefined }));
    await temporary.goto(url);
    await temporary.getByText("Временная консультация.", { exact: false }).waitFor({ timeout: 5000 });
    outcomes.push("GSC-07: temporary session notice");
    return outcomes;
  } catch (error) {
    throw new Error(outcomes.join("\n") + "\n" + error.message, { cause: error });
  } finally {
    await context.close();
  }
};
