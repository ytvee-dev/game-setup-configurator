import { useEffect, useRef, useState, useSyncExternalStore, type MouseEvent } from "react";
import { loadCatalogIndex, type CatalogCity } from "../api/catalog-index";
import { ConsultationSession } from "../session/session";
import { ChatRoute } from "./chat-route";
import { ConfiguratorRoute } from "./configurator-route";
import { Header } from "./header/header";
import { QuoteView } from "./quote-view";

function isConfigurator() {
  return window.location.pathname.replace(/\/$/, "") === "/configurator";
}

export function App() {
  if (window.location.pathname === "/" && new URLSearchParams(window.location.search).has("quote")) {
    return <QuoteView />;
  }
  return <ConsultationApp />;
}

function ConsultationApp() {
  const [session, setSession] = useState<ConsultationSession>();

  const [cities, setCities] = useState<CatalogCity[]>([]);
  const [catalogFailed, setCatalogFailed] = useState(false);

  useEffect(() => {
    const request = new AbortController();
    let mounted = true;
    let openedSession: ConsultationSession | undefined;
    async function open() {
      let publishedCities: CatalogCity[] = [];
      try {
        const signal = AbortSignal.any([request.signal, AbortSignal.timeout(8000)]);
        publishedCities = (await loadCatalogIndex(signal)).cities;
      } catch {
        if (!mounted) return;
        setCatalogFailed(true);
      }
      const opened = await ConsultationSession.open(publishedCities.map(({ id }) => id));
      if (!mounted) {
        opened.close();
        return;
      }
      openedSession = opened;
      setCities(publishedCities);
      setSession(opened);
    }
    void open();
    return () => {
      mounted = false;
      request.abort();
      openedSession?.close();
    };
  }, []);

  if (!session) {
    return (
      <main className="boot-status" aria-busy="true">
        <p role="status">Загружаем «Сборку»…</p>
      </main>
    );
  }

  return <ConsultationRoutes session={session} cities={cities} catalogFailed={catalogFailed} />;
}

function ConsultationRoutes({ session, cities, catalogFailed }: { session: ConsultationSession; cities: CatalogCity[]; catalogFailed: boolean }) {
  const { consultation, storage } = useSyncExternalStore(session.subscribe, session.getSnapshot);
  const [configurator, setConfigurator] = useState(isConfigurator);
  const [resetting, setResetting] = useState(false);
  const [chatDraft, setChatDraft] = useState<{ sessionId: string; text: string }>();
  const shell = useRef<HTMLDivElement>(null);
  const focusRoute = useRef(false);
  const draft = chatDraft?.sessionId === consultation.sessionId ? chatDraft.text : "";

  useEffect(() => {
    function restoreRoute() {
      focusRoute.current = true;
      setConfigurator(isConfigurator());
    }
    window.addEventListener("popstate", restoreRoute);
    return () => window.removeEventListener("popstate", restoreRoute);
  }, []);

  useEffect(() => {
    if (!focusRoute.current) return;
    focusRoute.current = false;
    shell.current?.querySelector("main")?.focus();
    if (configurator) window.scrollTo(0, 0);
  }, [configurator]);

  function navigate(event: MouseEvent<HTMLDivElement>) {
    if (
      event.defaultPrevented || event.button !== 0 ||
      event.metaKey || event.ctrlKey || event.shiftKey || event.altKey ||
      !(event.target instanceof Element)
    ) return;
    const link = event.target.closest<HTMLAnchorElement>("a[href]");
    if (!link || link.target || link.hasAttribute("download")) return;
    const path = link.getAttribute("href");
    if (path !== "/" && path !== "/configurator") return;

    event.preventDefault();
    if (path !== window.location.pathname || window.location.search || window.location.hash) {
      window.history.pushState(null, "", path);
    }
    if ((path === "/configurator") !== configurator) {
      focusRoute.current = true;
      setConfigurator(path === "/configurator");
    }
  }

  useEffect(() => {
    const viewport = window.visualViewport;
    const element = shell.current;
    if (configurator || !viewport || !element) return;

    function fitViewport() {
      if (viewport && element && viewport.scale === 1) {
        element.style.setProperty("--chat-height", viewport.height + "px");
      }
    }

    fitViewport();
    viewport.addEventListener("resize", fitViewport);
    return () => viewport.removeEventListener("resize", fitViewport);
  }, [configurator]);

  return (
    <div
      className={configurator ? "app-shell" : "app-shell app-shell--chat"}
      ref={shell}
      onClick={navigate}
    >
      <Header
        currentPage={configurator ? "configurator" : "chat"}
        location={cities.find(({ id }) => id === consultation.cityId)?.name ?? "Казахстан"}
        canReset={!resetting && (draft.length > 0 || consultation.revision > 0 || !!consultation.history)}
        onReset={() => {
          setChatDraft(undefined);
          setResetting(true);
          void session.reset().finally(() => setResetting(false));
        }}
      />
      {storage === "temporary" && (
        <p className="session-notice" role="status">
          Временная консультация. Данные сохраняются только до закрытия или обновления вкладки.
        </p>
      )}
      {catalogFailed && <p className="session-notice" role="status">Каталог недоступен. <button type="button" onClick={() => window.location.reload()}>Повторить</button></p>}
      {resetting ? <p role="status">Сбрасываем консультацию</p> : configurator ? (
        <ConfiguratorRoute consultation={consultation} session={session} />
      ) : (
        <ChatRoute
          key={consultation.sessionId}
          session={session}
          consultation={consultation}
          draft={draft}
          onDraftChange={(text) => setChatDraft({ sessionId: consultation.sessionId, text })}
          onRestoreDraft={(text) => setChatDraft((current) =>
            current?.sessionId === consultation.sessionId && current.text !== ""
              ? current
              : { sessionId: consultation.sessionId, text })}
          temporary={storage === "temporary"}
        />
      )}
    </div>
  );
}
