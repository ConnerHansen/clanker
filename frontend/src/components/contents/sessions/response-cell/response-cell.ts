import './response-cell.css';
import { Component } from '@components/component';
import { MarkdownViewer } from '@services/markdown-viewer';
import { ToolChainBlock, ToolChainItem } from '../tool-chain-block/tool-chain-block';

export class ResponseCell implements Component {
  private element: HTMLDivElement;
  private textOutput: HTMLDivElement;
  private bodyText: string = '';
  private active: boolean = true;
  private collapsed: boolean = true;
  private markdownViewer = new MarkdownViewer();

  private toolBlocks: HTMLElement[] = [];

  private viewMode: 'md' | 'raw' = 'md';
  private controls: HTMLDivElement;
  private toggleBtn: HTMLButtonElement;
  private copyBtn: HTMLButtonElement;

  constructor() {
    this.element = document.createElement('div');
    this.element.classList.add('response-cell', 'view');

    this.controls = document.createElement('div');
    this.controls.classList.add('response-controls');

    this.toggleBtn = document.createElement('button');
    this.toggleBtn.classList.add('view-toggle');
    this.toggleBtn.textContent = 'MD';
    this.toggleBtn.onclick = () => this.toggleViewMode();

    this.copyBtn = document.createElement('button');
    this.copyBtn.classList.add('copy-btn');
    this.copyBtn.innerHTML = '<i class="mdi mdi-content-copy"></i>';
    this.copyBtn.onclick = () => this.copyToClipboard();

    this.controls.append(this.toggleBtn, this.copyBtn);

    this.textOutput = document.createElement('div');
    this.textOutput.classList.add('response', 'raw', 'hidden');

    this.element.append(this.controls, this.textOutput);
  }

  begin() {
    this.active = true;
    this.element.classList.add('hidden');
    this.textOutput.classList.add('hidden');
  }

  append(text: string) {
    if (this.collapsed) {
      this.collapsed = false;
      this.element.classList.remove('hidden');
    }
    this.bodyText += text;
    if (this.bodyText.length > 0) {
      this.textOutput.classList.remove('hidden');
    }
    this.textOutput.textContent = this.bodyText;
    this.renderMarkdownSoon();
  }

  insertToolBlock(block: HTMLElement) {
    if (this.collapsed) {
      this.collapsed = false;
      this.element.classList.remove('hidden');
    }
    this.toolBlocks.push(block);
    this.element.insertBefore(block, this.textOutput);
    this.refreshChainClasses();
  }

  /** Try to collapse the current run of completed tool blocks into a chain. */
  tryCollapse() {
    this.collapseToolBlocks();
  }

  finalize() {
    if (!this.active) return;
    this.active = false;
    this.collapseToolBlocks();
    this.updateViewMode();
  }

  removeToolBlock(block: HTMLElement) {
    const idx = this.toolBlocks.indexOf(block);
    if (idx >= 0) this.toolBlocks.splice(idx, 1);
    block.remove();
    this.refreshChainClasses();
  }

  hasBody(): boolean {
    return this.bodyText.trim() !== '';
  }

  hasContent(): boolean {
    return this.hasBody() || this.toolBlocks.length > 0;
  }

  setBody(text: string) {
    this.bodyText = text;
    this.textOutput.classList.remove('hidden');
    this.textOutput.classList.add('response');
    if (this.bodyText.trim() !== '') {
      this.textOutput.textContent = this.bodyText;
      this.markdownViewer.renderMarkdown(this.bodyText, this.textOutput);
    }
  }

  setRawText(text: string) {
    this.bodyText = text;
    this.textOutput.classList.remove('hidden');
    this.textOutput.classList.add('response', 'raw');
    this.textOutput.textContent = this.bodyText;
  }

  finalizeStored() {
    this.active = false;
    this.collapseToolBlocks();
    this.updateViewMode();
  }

  component(): HTMLElement {
    return this.element;
  }

  private collapseToolBlocks() {
    if (this.toolBlocks.length < 2) return;
    // Only collapse a run of completed tool blocks; a pending block must stay
    // visible inline so the user can see work in flight.
    const completed = this.toolBlocks.filter(el => el.classList.contains('completed'));
    if (completed.length < 2 || completed.length !== this.toolBlocks.length) {
      this.unwrapChain();
      return;
    }
    this.unwrapChain();
    const items: ToolChainItem[] = this.toolBlocks.map(el => {
      const success = el.classList.contains('ok');
      const title = el.querySelector('.tc-title');
      const name = (title?.textContent || '').replace(/^Tool:\s*/, '').trim();
      return { name, success, element: el };
    });
    const chain = new ToolChainBlock(items);
    this.textOutput.parentNode?.insertBefore(chain.component(), this.textOutput);
  }

  private unwrapChain() {
    const chain = this.element.querySelector(':scope > .tool-chain-block');
    if (!chain) return;
    const parent = chain.parentNode;
    // Re-insert the tool blocks in place (the chain's constructor moved them
    // from this.toolBlocks into its body) and drop the chain.
    const body = chain.querySelector('.tcb-body');
    const items = body ? Array.from(body.children).filter(el => !el.classList.contains('tcb-collapse-header')) : [];
    for (const el of items) {
      parent?.insertBefore(el as Element, chain);
    }
    chain.remove();
  }

  private refreshChainClasses() {
    this.toolBlocks.forEach((block, i) => {
      block.classList.remove('chain-first', 'chain-last');
      if (i === 0) block.classList.add('chain-first');
      if (i === this.toolBlocks.length - 1) block.classList.add('chain-last');
    });
  }

  private markdownTimer?: ReturnType<typeof setTimeout>;
  private renderMarkdownSoon() {
    if (this.markdownTimer) return;
    this.markdownTimer = setTimeout(() => {
      this.markdownTimer = undefined;
      if (this.active) return;
      this.updateViewMode();
    }, 80);
  }

  private updateViewMode() {
    if (this.active) return;
    if (this.bodyText.trim() === '') return;

    if (this.viewMode === 'raw') {
      this.textOutput.classList.add('raw');
      this.textOutput.textContent = this.bodyText;
    } else {
      this.textOutput.classList.remove('raw');
      this.markdownViewer.renderMarkdown(this.bodyText, this.textOutput);
    }
  }

  private toggleViewMode() {
    this.viewMode = this.viewMode === 'md' ? 'raw' : 'md';
    this.toggleBtn.textContent = this.viewMode.toUpperCase();
    this.updateViewMode();
  }

  private copyToClipboard() {
    if (this.bodyText.trim() === '') return;
    navigator.clipboard.writeText(this.bodyText).then(() => {
      this.copyBtn.classList.add('copied');
      this.copyBtn.innerHTML = '<i class="mdi mdi-check"></i>';
      setTimeout(() => {
        this.copyBtn.classList.remove('copied');
        this.copyBtn.innerHTML = '<i class="mdi mdi-content-copy"></i>';
      }, 1500);
    }).catch(console.error);
  }
}
