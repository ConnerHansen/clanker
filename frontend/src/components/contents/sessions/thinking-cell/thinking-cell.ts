import './thinking-cell.css';
import { Component } from '@components/component';

export class ThinkingCell implements Component {
  private element: HTMLDivElement;
  private toggle: HTMLSpanElement;
  private output: HTMLDivElement;
  private text: string = '';
  private expanded: boolean = false;
  private finalized = false;

  constructor() {
    this.element = document.createElement('div');
    this.element.classList.add('thinking-cell', 'hidden');

    this.toggle = document.createElement('span');
    this.toggle.classList.add('thinking-toggle');
    this.toggle.onclick = () => {
      this.expanded = !this.expanded;
      this.render();
    };

    this.output = document.createElement('div');
    this.output.classList.add('thinking-output');

    this.element.append(this.toggle, this.output);
  }

  append(text: string) {
    if (this.finalized) return;
    this.text += text;
    if (this.element.classList.contains('hidden')) {
      this.element.classList.remove('hidden');
    }
    this.output.textContent = this.text;
    this.render();
  }

  finalize() {
    if (this.finalized) return;
    this.finalized = true;
    this.expanded = false;
    this.render();
  }

  isEmpty(): boolean {
    return this.text.trim() === '';
  }

  component(): HTMLElement {
    return this.element;
  }

  private render() {
    this.toggle.textContent = this.expanded ? '▼ [Hide Thought Details]' : '▶ [Show Thought Details]';
    if (this.expanded) {
      this.output.classList.remove('hidden');
    } else {
      this.output.classList.add('hidden');
    }
  }
}
