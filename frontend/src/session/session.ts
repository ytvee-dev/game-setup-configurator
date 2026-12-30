import { openDatabase, updateDatabase, type SessionChange } from "./storage";
import { createUuid } from "./uuid";
import type {
  BuildSelection,
  Consultation,
  Context,
  RequestKind,
  ResponseContext,
  SessionSnapshot,
} from "./types";

interface PendingRequest {
  readonly controller: AbortController;
  readonly context: Context;
  readonly kind: RequestKind;
  readonly baseCatalog: string | null;
}

interface RequestOptions {
  readonly catalogVersion?: string;
}

function normalizeCity(current: Consultation, cityIds: readonly string[]): Consultation {
  const cityId = current.cityId !== null && cityIds.includes(current.cityId)
    ? current.cityId
    : cityIds.length === 1 ? (cityIds[0] ?? null) : null;
  if (current.cityId === cityId) return current;
  return { ...current, cityId, catalogVersion: null, revision: current.revision + 1 };
}

function newConsultation(): Consultation {
  return {
    sessionId: createUuid(),
    revision: 0,
    catalogVersion: null,
    cityId: null,
    needs: {
      goal: null,
      budgetKzt: null,
      games: [],
      resolution: null,
      targetFps: null,
      wifi: null,
      usb: [],
      peripherals: [],
      notes: null,
    },
    lines: [],
    history: null,
  };
}

function sameRevision(left: Consultation, right: Consultation) {
  return (
    left.sessionId === right.sessionId &&
    left.revision === right.revision &&
    left.catalogVersion === right.catalogVersion
  );
}

export class ConsultationSession {
  private snapshot: SessionSnapshot;
  private channel?: BroadcastChannel;
  private closed = false;
  private queue = Promise.resolve();
  private readonly pending = new Map<string, PendingRequest>();
  private readonly listeners = new Set<() => void>();

  private constructor(consultation: Consultation, private readonly cityIds: readonly string[], private database?: IDBDatabase) {
    this.snapshot = { consultation, storage: database ? "persistent" : "temporary" };
    if (database && typeof BroadcastChannel === "function") {
      try {
        this.channel = new BroadcastChannel("gsc-consultation");
        this.channel.addEventListener("message", this.refresh);
      } catch {
        // Focus and visibility still trigger a read.
      }
    }
    window.addEventListener("focus", this.refresh);
    document.addEventListener("visibilitychange", this.onVisibilityChange);
  }

  static async open(cityIds: readonly string[] = []) {
    const normalize = (current: Consultation) => normalizeCity(current, cityIds);
    const initial = { ...newConsultation(), cityId: cityIds.length === 1 ? (cityIds[0] ?? null) : null };
    let read = initial;
    let database: IDBDatabase | undefined;
    try {
      database = await openDatabase(window.indexedDB);
      const { consultation } = await updateDatabase(database, initial, normalize, (saved) => {
        read = saved;
      });
      return new ConsultationSession(consultation, cityIds, database);
    } catch {
      database?.close();
      return new ConsultationSession(normalize(read), cityIds);
    }
  }

  getSnapshot = () => this.snapshot;

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  begin(kind: RequestKind, options?: RequestOptions) {
    if (this.closed) throw new Error("Consultation session is closed");
    const { sessionId, revision, catalogVersion, cityId, needs, lines } = this.snapshot.consultation;
    const version = kind === "restore" ? options?.catalogVersion : catalogVersion ?? options?.catalogVersion;
    const context: Context = {
      requestId: createUuid(),
      sessionId,
      revision,
      ...(version == null ? {} : { catalogVersion: version }),
      cityId,
      needs,
      lines,
    };
    const controller = new AbortController();
    this.pending.set(context.requestId, { context, controller, kind, baseCatalog: catalogVersion });
    return { context, signal: controller.signal };
  }

  cancel(requestId: string) {
    const request = this.pending.get(requestId);
    this.pending.delete(requestId);
    request?.controller.abort();
  }

  async isCurrent(response: ResponseContext) {
    await this.refresh();
    return this.matches(this.pending.get(response.requestId), response, this.snapshot.consultation);
  }

  accept(response: ResponseContext, build: BuildSelection, history?: Consultation["history"]) {
    const request = this.pending.get(response.requestId);
    if (
      !request ||
      request.kind === "read" ||
      build.cityId !== request.context.cityId ||
      build.revision !== response.revision ||
      build.catalogVersion !== response.catalogVersion
    ) return Promise.resolve(false);

    const { cityId, needs, lines } = build;
    const selection = structuredClone({
      cityId,
      needs,
      lines: lines.map(({ lineId, sku, quantity, owned }) => ({ lineId, sku, quantity, owned })),
      history,
    });
    return this.enqueue(async () => {
      const change = (current: Consultation) => {
        if (
          this.pending.get(response.requestId) !== request ||
          !this.matches(request, response, current)
        ) return current;

        return {
          sessionId: current.sessionId,
          revision: current.revision + 1,
          catalogVersion: response.catalogVersion,
          cityId: selection.cityId,
          needs: selection.needs,
          lines: selection.lines,
          history: selection.history === undefined ? current.history : selection.history,
        };
      };

      return this.update(change, response.requestId);
    });
  }

  reset() {
    return this.enqueue(() => this.update(() => ({ ...newConsultation(), cityId: this.cityIds.length === 1 ? (this.cityIds[0] ?? null) : null })));
  }

  refresh = () => this.enqueue(() => this.update((current) => normalizeCity(current, this.cityIds)));

  close() {
    this.closed = true;
    this.database?.close();
    this.channel?.close();
    window.removeEventListener("focus", this.refresh);
    document.removeEventListener("visibilitychange", this.onVisibilityChange);
    for (const id of this.pending.keys()) this.cancel(id);
    this.listeners.clear();
  }

  private onVisibilityChange = () => {
    if (document.visibilityState === "visible") void this.refresh();
  };

  private enqueue(operation: () => Promise<boolean>) {
    const result = this.queue.then(() => this.closed ? false : operation());
    this.queue = result.then(() => {}, () => {});
    return result;
  }

  private matches(request: PendingRequest | undefined, response: ResponseContext, current: Consultation) {
    return Boolean(
      request &&
      request.context.sessionId === response.sessionId &&
      request.context.revision === response.revision &&
      current.sessionId === response.sessionId &&
      current.revision === response.revision &&
      current.catalogVersion === request.baseCatalog &&
      response.catalogVersion &&
      (request.context.catalogVersion === undefined ||
        request.context.catalogVersion === response.catalogVersion),
    );
  }

  private async update(change: SessionChange, acceptedRequestId?: string) {
    const previous = this.snapshot.consultation;
    let read = previous;
    let consultation: Consultation;
    let written = false;
    let changed = false;
    const apply = (current: Consultation) => {
      const next = change(current);
      changed = next !== current;
      return next;
    };
    try {
      if (this.database) {
        ({ consultation, written } = await updateDatabase(this.database, previous, apply, (saved) => {
          read = saved;
        }));
      } else {
        consultation = apply(previous);
      }
    } catch {
      this.database?.close();
      this.database = undefined;
      this.channel?.close();
      this.channel = undefined;
      consultation = apply(read);
    }

    if (this.closed) return false;
    const storage = this.database ? "persistent" : "temporary";
    if (!sameRevision(previous, consultation) || storage !== this.snapshot.storage) {
      this.snapshot = { consultation, storage };
      for (const [id, request] of this.pending) {
        if (
          request.context.sessionId !== consultation.sessionId ||
          request.context.revision !== consultation.revision ||
          request.baseCatalog !== consultation.catalogVersion
        ) {
          if (changed && id === acceptedRequestId) this.pending.delete(id);
          else this.cancel(id);
        }
      }
      for (const listener of this.listeners) listener();
    }
    if (written) this.channel?.postMessage(null);
    return changed;
  }
}
