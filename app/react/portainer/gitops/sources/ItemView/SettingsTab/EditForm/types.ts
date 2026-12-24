import { boolean as yupBoolean, object, string } from 'yup';

import { intervalValidation } from '../../../components/IntervalField';

export interface SettingsFormValues {
  name: string;
  url: string;
  tlsSkipVerify: boolean;
  authEnabled: boolean;
  username: string;
  password: string;
  pollingEnabled: boolean;
  interval: string;
}

/**
 * The stored password only stays valid for the stored URL. The server asks for it again when the
 * URL changes or when TLS verification is turned off.
 */
export function isPasswordRequired(
  values: SettingsFormValues,
  initialValues: SettingsFormValues
) {
  return (
    values.authEnabled &&
    initialValues.authEnabled &&
    (values.url !== initialValues.url ||
      (values.tlsSkipVerify && !initialValues.tlsSkipVerify))
  );
}

export const validationSchema = object({
  name: string().required('Name is required'),
  url: string().required('Repository URL is required'),
  tlsSkipVerify: yupBoolean().defined(),
  authEnabled: yupBoolean().defined(),
  username: string().when('authEnabled', {
    is: true,
    then: (schema) => schema.required('Username is required'),
    otherwise: (schema) => schema.optional(),
  }),
  password: string().optional(),
  pollingEnabled: yupBoolean().defined(),
  interval: string()
    .default('')
    .when('pollingEnabled', {
      is: true,
      then: () => intervalValidation(),
    }),
});

export function getValidationSchema(initialValues: SettingsFormValues) {
  return validationSchema.shape({
    password: string().test(
      'password-required',
      'Enter the password again to change the URL or to skip TLS verification',
      (password, { parent }) =>
        !!password || !isPasswordRequired(parent, initialValues)
    ),
  });
}
