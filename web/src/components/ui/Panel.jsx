import React, { forwardRef } from 'react';
import { clsx } from 'clsx';

export function Panel({ className, ...rest }) {
  return <div className={clsx('glass-panel', className)} {...rest} />;
}

export function PanelHeader({ className, children, ...rest }) {
  return (
    <div className={clsx('panel-header', className)} {...rest}>
      {children}
    </div>
  );
}

export function PanelBody({ className, padding = 'default', children, ...rest }) {
  const map = {
    default: 'padding-md',
    none: 'padding-none',
    sm: 'padding-sm',
    lg: 'padding-lg',
  };
  const cls = typeof padding === 'string' ? map[padding] || padding : padding;
  return (
    <div className={clsx('panel-body', cls, className)} {...rest}>
      {children}
    </div>
  );
}

const variantClasses = {
  primary: 'btn btn-primary',
  ghost:   'btn btn-ghost',
  danger:  'btn btn-danger',
  success: 'btn btn-success',
  amber:   'btn btn-amber',
};

const sizeClasses = {
  sm: 'btn-sm',
  md: '',
  lg: 'btn-lg',
};

export const Button = forwardRef(function Button(
  { variant = 'primary', size = 'md', className, disabled, children, ...rest },
  ref
) {
  return (
    <button
      ref={ref}
      disabled={disabled}
      aria-disabled={disabled || undefined}
      className={clsx(
        variantClasses[variant] || variantClasses.primary,
        sizeClasses[size] || '',
        disabled && 'btn-disabled',
        className
      )}
      {...rest}
    >
      {children}
    </button>
  );
});

const BADGE_VARIANTS = {
  green:  'badge badge-green',
  cyan:   'badge badge-cyan',
  purple: 'badge badge-purple',
  amber:  'badge badge-amber',
  rose:   'badge badge-rose',
  red:    'badge badge-red',
  muted:  'badge badge-muted',
};

export function Badge({ variant = 'cyan', className, children, ...rest }) {
  return (
    <span className={clsx(BADGE_VARIANTS[variant] || BADGE_VARIANTS.cyan, className)} {...rest}>
      {children}
    </span>
  );
}

export function Skeleton({ lines = 1, height = '1rem', gap = '8px', className }) {
  return (
    <div className={clsx('layout-stack-xs', className)} aria-hidden="true">
      {Array.from({ length: lines }).map((_, i) => (
        <div
          key={i}
          className="skeleton-line"
          style={{
            height: typeof height === 'string' ? (Array.isArray(height) ? height[i % height.length] : height) : height,
            width: lines > 1 ? (i === lines - 1 ? '60%' : `${85 - Math.random() * 20}%`) : '100%',
            marginBottom: i < lines - 1 ? gap : 0,
          }}
        />
      ))}
    </div>
  );
}

export function LoadingPanel({ title = 'Loading…', lines = 4 }) {
  return (
    <Panel aria-busy="true" role="status">
      <PanelBody padding="md" className="layout-stack-sm">
        <div className="row align-center gap-xs">
          <div className="pulse-dot pulse-dot-cyan" />
          <span className="font-display text-sm font-700">{title}</span>
        </div>
        <Skeleton lines={lines} />
      </PanelBody>
    </Panel>
  );
}

export function ErrorBanner({ title = 'Error', message, onRetry, detail }) {
  return (
    <div
      className="error-banner"
      role="alert"
      aria-live="polite"
    >
      <div className="row align-start justify-between gap-sm">
        <div className="layout-stack-xs">
          <h3 className="font-display text-sm font-700 text-white">{title}</h3>
          {message && <p className="text-xs text-muted">{message}</p>}
          {detail && <p className="text-2xs font-mono text-dim mt-xs">{detail}</p>}
        </div>
        {onRetry && (
          <Button variant="ghost" size="sm" onClick={onRetry}>
            Retry
          </Button>
        )}
      </div>
    </div>
  );
}

export function SectionTitle({ icon: Icon, title, subtitle, action, badge }) {
  return (
    <div className="row justify-between align-center gap-sm wrap">
      <div className="row align-center gap-sm">
        {Icon && <Icon size={20} className="text-cyan" aria-hidden="true" />}
        <div>
          <h3 className="font-display text-md font-700 flex align-center gap-xs">
            {title}
            {badge}
          </h3>
          {subtitle && <p className="text-xs text-muted mt-xs">{subtitle}</p>}
        </div>
      </div>
      {action}
    </div>
  );
}
