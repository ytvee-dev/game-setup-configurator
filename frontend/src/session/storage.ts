import type { Consultation } from "./types";

const databaseName = "gsc-consultation";
const storeName = "consultations";
const activeKey = "active";

export function openDatabase(factory: IDBFactory): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = factory.open(databaseName, 1);
    request.onupgradeneeded = () => request.result.createObjectStore(storeName);
    request.onerror = () => reject(request.error);
    let blocked = false;
    request.onblocked = () => {
      blocked = true;
      reject(new Error("IndexedDB upgrade is blocked"));
    };
    request.onsuccess = () => {
      const database = request.result;
      if (blocked) {
        database.close();
        return;
      }
      database.onversionchange = () => database.close();
      resolve(database);
    };
  });
}

export type SessionChange = (current: Consultation) => Consultation;

export function updateDatabase(
  database: IDBDatabase,
  initial: Consultation,
  change: SessionChange,
  onRead: (current: Consultation) => void,
): Promise<{ consultation: Consultation; written: boolean }> {
  return new Promise((resolve, reject) => {
    const transaction = database.transaction(storeName, "readwrite");
    const store = transaction.objectStore(storeName);
    const read = store.get(activeKey);
    let consultation = initial;
    let written = false;

    transaction.oncomplete = () => resolve({ consultation, written });
    transaction.onabort = () => reject(transaction.error);
    read.onsuccess = () => {
      const saved = read.result as Consultation | undefined;
      const current = saved ?? initial;
      onRead(current);
      try {
        consultation = change(current);
        written = !saved || consultation !== current;
        if (written) store.put(consultation, activeKey);
      } catch {
        transaction.abort();
      }
    };
  });
}
