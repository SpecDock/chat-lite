import { useEffect, useRef, useState } from 'react';
import { Check, CornerDownLeft, PenLine, X } from 'lucide-react';
import type { ChoiceAnswerItemDTO, ChoiceRequestDTO } from '../../shared/types';
import './choice-prompt.css';

type DraftAnswer = { selected: string[]; other: string; otherOpen: boolean };

function initialDrafts(request: ChoiceRequestDTO): Record<string, DraftAnswer> {
  const next: Record<string, DraftAnswer> = {};
  for (const question of request.questions) next[question.id] = { selected: [], other: '', otherOpen: false };
  return next;
}

export default function ChoicePrompt({ request, busy, error, onSubmit, onCancel }: {
  request: ChoiceRequestDTO;
  busy?: boolean;
  error?: string;
  onSubmit: (answers: ChoiceAnswerItemDTO[]) => void;
  onCancel: () => void;
}) {
  const [drafts, setDrafts] = useState<Record<string, DraftAnswer>>(() => initialDrafts(request));
  const [validationError, setValidationError] = useState('');
  const otherRefs = useRef<Record<string, HTMLTextAreaElement | null>>({});

  useEffect(() => {
    setDrafts(initialDrafts(request));
    setValidationError('');
  }, [request]);

  const toggleOption = (questionId: string, label: string, multiSelect: boolean) => {
    setValidationError('');
    setDrafts(current => {
      const draft = current[questionId] || { selected: [], other: '', otherOpen: false };
      const selected = multiSelect
        ? draft.selected.includes(label) ? draft.selected.filter(item => item !== label) : [...draft.selected, label]
        : draft.selected.includes(label) ? [] : [label];
      return { ...current, [questionId]: { selected, other: '', otherOpen: false } };
    });
  };

  const openOther = (questionId: string) => {
    setValidationError('');
    setDrafts(current => ({ ...current, [questionId]: { selected: [], other: current[questionId]?.other || '', otherOpen: true } }));
    window.setTimeout(() => otherRefs.current[questionId]?.focus(), 0);
  };

  const setOther = (questionId: string, other: string) => {
    setValidationError('');
    setDrafts(current => ({ ...current, [questionId]: { selected: [], other, otherOpen: true } }));
  };

  const submit = () => {
    const answers: ChoiceAnswerItemDTO[] = [];
    for (const question of request.questions) {
      const draft = drafts[question.id] || { selected: [], other: '', otherOpen: false };
      const other = draft.other.trim();
      if (!other && draft.selected.length === 0) {
        setValidationError(`请完成第 ${request.questions.indexOf(question) + 1} 题后再发送`);
        return;
      }
      answers.push({
        questionId: question.id,
        ...(other ? { other } : { selected: draft.selected }),
      });
    }
    setValidationError('');
    onSubmit(answers);
  };

  return (
    <section className="choice-prompt" aria-label="选择回答">
      <div className="choice-prompt__head">
        <span className="choice-prompt__badge">需要你确认</span>
        <span className="choice-prompt__hint">选择后助手会继续，也可以填写「其他」</span>
        <button type="button" className="choice-prompt__skip" onClick={onCancel} disabled={busy} title="跳过提问并让助手继续">
          <X size={15} aria-hidden="true" /> 跳过
        </button>
      </div>
      <div className="choice-prompt__questions">
        {request.questions.map((question, index) => {
          const draft = drafts[question.id] || { selected: [], other: '', otherOpen: false };
          const otherActive = draft.otherOpen || draft.other.trim().length > 0;
          return (
            <div className="choice-prompt__question" key={question.id}>
              <div className="choice-prompt__title">
                <span className="choice-prompt__index">{index + 1}</span>
                {question.header && <span className="choice-prompt__header">{question.header}</span>}
                <span className="choice-prompt__text">{question.question}</span>
                {question.multiSelect && <span className="choice-prompt__multi">可多选</span>}
              </div>
              <div className="choice-prompt__options" role={question.multiSelect ? 'group' : 'radiogroup'} aria-label={question.question}>
                {question.options.map(option => {
                  const selected = !otherActive && draft.selected.includes(option.label);
                  return (
                    <button
                      key={option.label}
                      type="button"
                      className={`choice-prompt__option${selected ? ' is-selected' : ''}`}
                      role={question.multiSelect ? 'checkbox' : 'radio'}
                      aria-checked={selected}
                      disabled={busy}
                      onClick={() => toggleOption(question.id, option.label, question.multiSelect)}
                    >
                      <span className="choice-prompt__marker" aria-hidden="true">{selected && <Check size={13} />}</span>
                      <span className="choice-prompt__option-body">
                        <span className="choice-prompt__option-label">{option.label}</span>
                        {option.description && <span className="choice-prompt__option-desc">{option.description}</span>}
                      </span>
                    </button>
                  );
                })}
                <button
                  type="button"
                  className={`choice-prompt__option choice-prompt__option--other${otherActive ? ' is-selected' : ''}`}
                  aria-pressed={otherActive}
                  disabled={busy}
                  onClick={() => openOther(question.id)}
                >
                  <span className="choice-prompt__marker" aria-hidden="true"><PenLine size={13} /></span>
                  <span className="choice-prompt__option-body">
                    <span className="choice-prompt__option-label">其他（自己填写）</span>
                  </span>
                </button>
              </div>
              {otherActive && (
                <textarea
                  ref={node => { otherRefs.current[question.id] = node; }}
                  className="choice-prompt__other-input"
                  rows={2}
                  maxLength={2000}
                  value={draft.other}
                  disabled={busy}
                  placeholder="输入你的想法，将替代上面的选项直接发给助手"
                  onChange={event => setOther(question.id, event.target.value)}
                  onKeyDown={event => {
                    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
                      event.preventDefault();
                      submit();
                    }
                  }}
                />
              )}
            </div>
          );
        })}
      </div>
      {(validationError || error) && <div className="choice-prompt__error" role="alert">{validationError || error}</div>}
      <div className="choice-prompt__actions">
        <span className="choice-prompt__shortcut">Ctrl / ⌘ + Enter 发送</span>
        <button type="button" className="choice-prompt__submit" onClick={submit} disabled={busy}>
          {busy ? '提交中...' : '发送选择'} <CornerDownLeft size={15} aria-hidden="true" />
        </button>
      </div>
    </section>
  );
}
