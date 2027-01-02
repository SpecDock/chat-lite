import { useEffect, useRef, useState } from 'react';
import { ChevronDown, ChevronUp, Pencil, X } from 'lucide-react';
import type { ChoiceAnswerItemDTO, ChoiceRequestDTO } from '../../shared/types';
import './choice-prompt.css';

export default function ChoicePrompt({ request, busy, error, onSubmit, onCancel }: {
  request: ChoiceRequestDTO;
  busy?: boolean;
  error?: string;
  onSubmit: (answers: ChoiceAnswerItemDTO[]) => void;
  onCancel: () => void;
}) {
  const [index, setIndex] = useState(0);
  const [answers, setAnswers] = useState<Record<string, ChoiceAnswerItemDTO>>({});
  const [otherText, setOtherText] = useState('');
  const [localError, setLocalError] = useState('');
  const otherRef = useRef<HTMLInputElement | null>(null);

  const questions = request.questions || [];
  const question = questions[index];

  useEffect(() => {
    setIndex(0);
    setAnswers({});
    setOtherText('');
    setLocalError('');
  }, [request]);

  const moveTo = (next: number) => {
    if (next < 0 || next >= questions.length) return;
    setLocalError('');
    setIndex(next);
    setOtherText(answers[questions[next].id]?.other || '');
  };

  const finish = (nextAnswers: Record<string, ChoiceAnswerItemDTO>) => {
    const missing = questions.findIndex(item => !nextAnswers[item.id]);
    if (missing >= 0) {
      setIndex(missing);
      setOtherText(nextAnswers[questions[missing].id]?.other || '');
      setLocalError(`还有第 ${missing + 1} 题未完成，可用上下箭头切换`);
      return;
    }
    setLocalError('');
    onSubmit(questions.map(item => nextAnswers[item.id]));
  };

  const advance = (nextAnswers: Record<string, ChoiceAnswerItemDTO>) => {
    if (index + 1 < questions.length) {
      setIndex(index + 1);
      setOtherText(nextAnswers[questions[index + 1].id]?.other || '');
      setLocalError('');
    } else {
      finish(nextAnswers);
    }
  };

  const pick = (label: string) => {
    if (busy || !question) return;
    const current = answers[question.id];
    if (question.multiSelect) {
      const selected = current?.selected || [];
      const nextSelected = selected.includes(label) ? selected.filter(item => item !== label) : [...selected, label];
      setAnswers({ ...answers, [question.id]: { questionId: question.id, selected: nextSelected } });
      return;
    }
    const nextAnswers = { ...answers, [question.id]: { questionId: question.id, selected: [label] } };
    setAnswers(nextAnswers);
    advance(nextAnswers);
  };

  const commitOther = () => {
    if (busy || !question) return;
    const text = otherText.trim();
    if (!text) return;
    const nextAnswers = { ...answers, [question.id]: { questionId: question.id, other: text } };
    setAnswers(nextAnswers);
    otherRef.current?.blur();
    advance(nextAnswers);
  };

  const skipCurrent = () => {
    if (busy || !question) return;
    const nextAnswers = { ...answers, [question.id]: { questionId: question.id, other: '用户跳过本题' } };
    setAnswers(nextAnswers);
    advance(nextAnswers);
  };

  if (!question) return null;
  const current = answers[question.id];
  const selected = current?.selected || [];
  const otherSelected = Boolean(current?.other);

  return (
    <section className="choice-prompt" aria-label="选择回答">
      <div className="choice-prompt__head">
        <div className="choice-prompt__question">{question.question}</div>
        <div className="choice-prompt__nav">
          <button type="button" className="choice-prompt__nav-btn" disabled={busy || index === 0} onClick={() => moveTo(index - 1)} aria-label="上一题" title="上一题">
            <ChevronUp size={15} aria-hidden="true" />
          </button>
          <span className="choice-prompt__progress">{index + 1}/{questions.length}</span>
          <button type="button" className="choice-prompt__nav-btn" disabled={busy || index >= questions.length - 1} onClick={() => moveTo(index + 1)} aria-label="下一题" title="下一题">
            <ChevronDown size={15} aria-hidden="true" />
          </button>
          <button type="button" className="choice-prompt__close" disabled={busy} onClick={onCancel} aria-label="关闭提问" title="跳过全部提问">
            <X size={16} aria-hidden="true" />
          </button>
        </div>
      </div>

      <div className="choice-prompt__options" role={question.multiSelect ? 'group' : 'radiogroup'} aria-label={question.question}>
        {question.options.map((option, optionIndex) => {
          const isSelected = !otherSelected && selected.includes(option.label);
          return (
            <button
              key={option.label}
              type="button"
              className={`choice-prompt__option${isSelected ? ' is-selected' : ''}`}
              role={question.multiSelect ? 'checkbox' : 'radio'}
              aria-checked={isSelected}
              disabled={busy}
              onClick={() => pick(option.label)}
            >
              <span className="choice-prompt__letter" aria-hidden="true">{String.fromCharCode(65 + optionIndex)}</span>
              <span className="choice-prompt__option-body">
                <span className="choice-prompt__option-label">{option.label}</span>
                {option.description && <span className="choice-prompt__option-desc">{option.description}</span>}
              </span>
            </button>
          );
        })}

        <div className="choice-prompt__other-row">
          <Pencil size={15} className="choice-prompt__pencil" aria-hidden="true" />
          <input
            ref={otherRef}
            type="text"
            className="choice-prompt__other-input"
            maxLength={2000}
            value={otherText}
            disabled={busy}
            placeholder={question.multiSelect ? '可多选，或用「其他」自己填写，回车继续' : '在这里输入...'}
            aria-label="其他：自己填写"
            onChange={event => {
              setOtherText(event.target.value);
              setLocalError('');
            }}
            onKeyDown={event => {
              if (event.key === 'Enter') {
                event.preventDefault();
                commitOther();
              }
            }}
          />
          <button type="button" className="choice-prompt__skip" disabled={busy} onClick={skipCurrent} title="跳过本题">
            跳过
          </button>
        </div>
      </div>

      {(localError || error) && <div className="choice-prompt__error" role="alert">{localError || error}</div>}
    </section>
  );
}
