import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { ScheduleEditor, ScheduledPane, ScheduleStatus } from './Schedules';

afterEach(cleanup);
const task = {
  id: 'one',
  session_id: 'agent',
  name: 'Briefing',
  prompt: 'Review builds',
  every: '15m',
  next: 123,
  mode: 'continue',
};

test('switch to a calendar task without sending a second trigger', () => {
  const act = vi.fn();
  render(() => <ScheduleEditor task={task} act={act} close={vi.fn()} error="" />);
  fireEvent.input(screen.getByLabelText(/When/), { target: { value: 'calendar' } });
  fireEvent.input(screen.getByPlaceholderText('0 8 * * 1-5'), { target: { value: '30 9 * * 1-5' } });
  fireEvent.input(screen.getByLabelText(/Time zone/), { target: { value: 'Europe/London' } });
  fireEvent.input(screen.getByLabelText(/Between runs/), { target: { value: 'fresh' } });
  fireEvent.click(screen.getByLabelText(/Notify me/));
  expect(act).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Save'));
  expect(act).toHaveBeenCalledWith('save', {
    ...task,
    every: undefined,
    mode: 'fresh',
    cron: '30 9 * * 1-5',
    timezone: 'Europe/London',
    notify: true,
  });
});

test('open a report, edit timing, resume or run independently', () => {
  const act = vi.fn(),
    edit = vi.fn(),
    restart = vi.fn(),
    open = vi.fn();
  const paused = { ...task, paused: true, unread: true };
  render(() => <ScheduledPane restart={restart} tasks={[paused]} open={open} edit={edit} act={act} />);
  fireEvent.click(screen.getByText('● Briefing'));
  expect(open).toHaveBeenCalledWith(paused);
  const menu = () => fireEvent.click(screen.getByLabelText('Actions for Briefing'));
  menu();
  fireEvent.click(screen.getByText('Edit schedule…'));
  expect(edit).toHaveBeenCalledWith(paused);
  menu();
  fireEvent.click(screen.getByText('Resume'));
  menu();
  fireEvent.click(screen.getByText('Run now'));
  menu();
  fireEvent.click(screen.getByText('Restart fresh…'));
  expect(restart).toHaveBeenCalledWith(paused);
  expect(act.mock.calls).toEqual([
    ['resume', paused],
    ['run', paused],
  ]);
});

test('status opens the editor and errors keep the task editable', () => {
  const act = vi.fn(),
    edit = vi.fn();
  render(() => <ScheduleStatus task={task} edit={edit} />);
  fireEvent.click(screen.getByText('Every 15m'));
  expect(edit).toHaveBeenCalled();
  expect(screen.queryByText('Run now')).toBeNull();
  render(() => <ScheduleEditor task={task} act={act} close={vi.fn()} error="Bad time zone" />);
  expect(screen.getByRole('alert').textContent).toBe('Bad time zone');
  fireEvent.click(screen.getByText('Remove schedule…'));
  expect(act).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Remove schedule'));
  expect(act).toHaveBeenCalledWith('remove', task);
});
