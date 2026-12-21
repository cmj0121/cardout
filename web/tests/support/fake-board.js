// A stand-in for views/board.js that app.test.js loads in its place: it
// records each render, update and stop, and its update answers `answer`.
import { pickRepo } from "../../static/js/views/board.js";

const board = { renders: [], updates: [], stops: 0, answer: true };
export default board;

export { pickRepo };

export function render(_el, { route }) {
  board.renders.push(route);
  const stop = () => {
    board.stops++;
  };
  stop.update = (next) => {
    board.updates.push(next);
    return board.answer;
  };
  return stop;
}

export const loadError = () => null;
