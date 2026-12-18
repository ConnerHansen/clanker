import { Component } from "@components/component";
import './tool-chain-block.css';

export interface ToolChainItem {
  name: string;
  success: boolean;
  // Optional DOM element (tool block) rendered when expanded.
  element: HTMLElement;
}

function uniqueNames(items: ToolChainItem[], max = 3): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const it of items) {
    const n = it.name.includes('.') ? it.name.replace(/\./g, '-') : it.name;
    if (!seen.has(n) && out.length < max) {
      seen.add(n);
      out.push(n);
    }
  }
  return out;
}

export class ToolChainBlock implements Component {
  private element: HTMLDivElement;
  private headerEl: HTMLDivElement;
  private bodyEl: HTMLDivElement;
  private collapseHeader: HTMLDivElement;
  private expanded = false;

  constructor(items: ToolChainItem[]) {
    const allOk = items.every(i => i.success);
    const allFailed = items.every(i => !i.success);
    const statusClass = allOk ? 'all-ok' : allFailed ? 'all-failed' : 'mixed';

    this.element = document.createElement('div');
    this.element.classList.add('tool-chain-block', statusClass);

    this.headerEl = document.createElement('div');
    this.headerEl.classList.add('tcb-header', statusClass);
    const names = uniqueNames(items).join(', ');
    this.headerEl.textContent = `${items.length} tools called (${names})`;

    this.bodyEl = document.createElement('div');
    this.bodyEl.classList.add('tcb-body');
    this.bodyEl.style.display = 'none';

    this.collapseHeader = document.createElement('div');
    this.collapseHeader.classList.add('tcb-collapse-header');
    this.collapseHeader.textContent = 'Click here to collapse';
    this.collapseHeader.addEventListener('click', () => this.toggle());
    this.bodyEl.appendChild(this.collapseHeader);

    for (const item of items) {
      this.bodyEl.appendChild(item.element);
    }

    this.element.append(this.headerEl, this.bodyEl);

    this.element.addEventListener('click', () => {
      if (!this.expanded) this.toggle();
    });
  }

  component(): HTMLElement {
    return this.element;
  }

  isExpanded(): boolean {
    return this.expanded;
  }

  toggle() {
    this.expanded = !this.expanded;
    this.bodyEl.style.display = this.expanded ? 'block' : 'none';
  }

  destroy() {}
}
