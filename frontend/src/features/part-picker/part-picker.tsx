import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { useRef, useState, type ReactElement } from "react";
import { CatalogList } from "../catalog/catalog-list";
import "./part-picker.css";

type PartAction = { type: "add" } | { type: "replace"; lineId: string; owned: boolean };

export type PartChoice = {
  action: PartAction;
  category: string;
  sku: string;
  owned: boolean;
};

type PartPickerProps = {
  action: PartAction;
  category: string;
  categoryName: string;
  cityId: string | null;
  catalogVersion?: string | null;
  trigger: ReactElement;
  onChoose: (choice: PartChoice) => void;
};

export function PartPicker({
  action,
  category,
  categoryName,
  cityId,
  catalogVersion,
  trigger,
  onChoose,
}: PartPickerProps) {
  const [open, setOpen] = useState(false);
  const content = useRef<HTMLDivElement>(null);

  function choose({ sku, owned }: { sku: string; owned: boolean }) {
    setOpen(false);
    onChoose({ action, category, sku, owned });
  }

  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Trigger asChild>{trigger}</Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className="part-picker-overlay" />
        <Dialog.Content
          ref={content}
          className="part-picker"
          aria-describedby={undefined}
          onOpenAutoFocus={(event) => {
            const search = content.current?.querySelector<HTMLInputElement>('input[type="search"]');
            if (search) {
              event.preventDefault();
              search.focus();
            }
          }}
        >
          <header className="part-picker-header">
            <Dialog.Title>{categoryName}</Dialog.Title>
            <Dialog.Close asChild>
              <button type="button" aria-label="Закрыть поиск">
                <X size={20} aria-hidden="true" />
              </button>
            </Dialog.Close>
          </header>
          <CatalogList
            replaceOwned={action.type === "replace" ? action.owned : undefined}
            category={category}
            cityId={cityId}
            catalogVersion={catalogVersion}
            onChoose={choose}
          />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
