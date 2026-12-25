import { fireEvent, render, screen, within } from '@testing-library/react';
import { expectNoSeriousIssues } from '../../test/a11y';
import { ClipFrames, clock } from './ClipFrames';
import { Confusion, confusionWords } from './Confusion';
import { CLIP_CARD, CONFUSION_CARD, SALIENCY_CARD } from './fixtures';
import { Saliency } from './Saliency';

test('the confusion table counts right answers on the diagonal and names the most common mistake', async () => {
  const { container } = render(<Confusion data={CONFUSION_CARD.chart.confusion} />);
  expect(screen.getByText('On the test rows it names the right class for 92 of 110 (83.6%). The most common mistake reads beta as alpha, 6 times.')).toBeInTheDocument();
  const table = screen.getByRole('table', { name: /Test rows by actual class/ });
  expect(within(table).getAllByRole('row')).toHaveLength(4);
  expect(container.querySelectorAll('.confusion-right')).toHaveLength(3);
  await expectNoSeriousIssues(container);
});

test('a confusion with one class or uneven rows draws nothing, and an empty one says so', () => {
  expect(render(<Confusion data={{ labels: ['a'], counts: [[3]] }} />).container).toBeEmptyDOMElement();
  expect(render(<Confusion data={{ labels: ['a', 'b'], counts: [[1, 2]] }} />).container).toBeEmptyDOMElement();
  expect(confusionWords({ labels: ['a', 'b'], counts: [[0, 0], [0, 0]] })).toBe('The test rows held no class.');
  expect(confusionWords({ labels: ['a', 'b'], counts: [[4, 0], [0, 5]] })).toBe('On the test rows it names the right class for 9 of 9 (100%).');
});

test('saliency shows at most six images with their heat maps, and the heat map can be hidden', async () => {
  const shots = Array.from({ length: 8 }, (_, i) => ({ ...SALIENCY_CARD.chart.images[0], key: `k${i}` }));
  const { container } = render(<Saliency shots={shots} />);
  expect(screen.getAllByRole('img')).toHaveLength(6);
  expect(container.querySelectorAll('.saliency-heat')).toHaveLength(6);
  expect(screen.getByRole('img', { name: 'Image k0, alpha, chance 90%' })).toBeInTheDocument();
  fireEvent.click(screen.getByLabelText('Show the heat map'));
  expect(container.querySelectorAll('.saliency-heat')).toHaveLength(0);
  await expectNoSeriousIssues(container);
});

test('clip frames show each clip with its frames and the frame that drove the score most', async () => {
  const { container } = render(<ClipFrames clips={CLIP_CARD.chart.clips} />);
  const clip = screen.getByRole('region', { name: 'Clip clip-1' });
  expect(within(clip).getByText('The frame at 0:09 drove the score most.')).toBeInTheDocument();
  expect(within(clip).getAllByRole('listitem')).toHaveLength(4);
  expect(within(clip).getByText('0:09, 55% of the score')).toBeInTheDocument();
  expect(container.querySelectorAll('.clip-frame-top')).toHaveLength(2);
  expect(clock(75.4)).toBe('1:15');
  expect(render(<ClipFrames clips={[{ key: 'x', frames: [] }]} />).container).toBeEmptyDOMElement();
  await expectNoSeriousIssues(container);
});
