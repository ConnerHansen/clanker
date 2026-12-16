import { Component } from 'components/component';
import { FeedController } from '../feed-controller';
import './message-body.css';

export class MessageBody implements Component {
  private element: HTMLDivElement;
  private feedController: FeedController;

  constructor() {
    this.element = document.createElement('div');
    this.element.classList.add('message-body', 'view');
    this.feedController = new FeedController(this.element);
  }

  component(): HTMLElement {
    return this.element;
  }

  public run() {
    this.feedController.run();
  }
}
