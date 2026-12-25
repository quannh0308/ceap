import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { BlockCard } from './BlockCard';

const url = 'https://us-east-1.console.aws.amazon.com/cloudwatch/home?region=us-east-1#logsV2:log-groups/log-group/$252Faws$252Fsagemaker$252FTrainingJobs/log-events/job$252Falgo-1-1798224850';

test('a block whose job failed links that job\'s own log stream', () => {
  render(
    <MemoryRouter>
      <BlockCard family="f" recipeId="r" block="train" swappable={false} approve={false} me={[]} view={{ state: 'passed', block: {
        block: 'train', state: 'passed', sentence: 'No candidate of 1 passed.',
        logs: [{ label: 'Logs of the xgboost job on sagemaker', url }],
      } }} />
    </MemoryRouter>,
  );
  expect(screen.getByRole('link', { name: 'Logs of the xgboost job on sagemaker' })).toHaveAttribute('href', url);
});

test('a train step a job stopped reads failed, with its cause and its log link', () => {
  const glue = 'https://us-east-1.console.aws.amazon.com/cloudwatch/home?region=us-east-1#logsV2:log-groups/log-group/x/log-events/jr_1';
  render(
    <MemoryRouter>
      <BlockCard family="f" recipeId="r" block="train" swappable={false} approve={false} me={[]} view={{ state: 'failed',
        reason: 'The train step stopped: the Glue job ceap-dev-recipe ran past its 30-minute time limit, so the step stopped.',
        block: { block: 'train', state: 'failed', logs: [{ label: 'Log of the Glue job ceap-dev-recipe', url: glue }] } }} />
    </MemoryRouter>,
  );
  expect(screen.getByText('Failed')).toBeInTheDocument();
  expect(screen.getByText(/ran past its 30-minute time limit/)).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Log of the Glue job ceap-dev-recipe' })).toHaveAttribute('href', glue);
});
